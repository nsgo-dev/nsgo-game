package render3d_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPointShadowAtlasValidationAndUniformLayout(t *testing.T) {
	if render3d.MaxShadowedPointLights != 4 {
		t.Fatalf("MaxShadowedPointLights = %d, want 4", render3d.MaxShadowedPointLights)
	}
	if render3d.PointShadowAtlasTileSize != 64 {
		t.Fatalf("PointShadowAtlasTileSize = %d, want 64", render3d.PointShadowAtlasTileSize)
	}
	if render3d.PointShadowAtlasUniformSize != 272 {
		t.Fatalf("PointShadowAtlasUniformSize = %d, want 272", render3d.PointShadowAtlasUniformSize)
	}

	// Grid sizing keeps 1-light atlases at 3x2 faces (zero extra VRAM over PointShadowMap).
	for _, tc := range []struct {
		maxLights uint32
		wantW     uint32
		wantH     uint32
	}{
		{1, 3 * 64, 2 * 64},
		{2, 6 * 64, 2 * 64},
		{3, 6 * 64, 4 * 64},
		{4, 6 * 64, 4 * 64},
		{0, 6 * 64, 4 * 64},
	} {
		w, h := (render3d.PointShadowConfig{FaceResolution: 64, MaxLights: tc.maxLights}).PointAtlasSize()
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("MaxLights=%d PointAtlasSize = %dx%d, want %dx%d", tc.maxLights, w, h, tc.wantW, tc.wantH)
		}
	}

	pt := render3d.PointLight{Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3One(), Intensity: 10, Range: 12}
	emptyU, err := render3d.NewPointShadowAtlasUniform(nil, render3d.DefaultPointShadowConfig())
	if err != nil || emptyU.TileCount != 0 {
		t.Fatalf("NewPointShadowAtlasUniform(nil) = %+v, %v", emptyU, err)
	}

	five := []render3d.PointLight{pt, pt, pt, pt, pt}
	if _, err := render3d.NewPointShadowAtlasUniform(five, render3d.DefaultPointShadowConfig()); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Fatalf("5 point lights err = %v, want ErrInvalidLocalShadow", err)
	}
	if err := (render3d.PointShadowConfig{MaxLights: 5}).Validate(); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Fatalf("MaxLights=5 err = %v, want ErrInvalidLocalShadow", err)
	}
	if err := (render3d.PointShadowConfig{LightRadius: -0.1}).Validate(); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Fatalf("negative LightRadius err = %v, want ErrInvalidLocalShadow", err)
	}

	// LightRig.PointShadowTiles validation.
	for name, tiles := range map[string][]int32{
		"too-many":     make([]int32, render3d.MaxPointLights+1),
		"below-minus1": {-2},
		"at-limit":     {render3d.MaxShadowedPointLights},
	} {
		rig := render3d.LightRig{Point: []render3d.PointLight{pt}, PointShadowTiles: tiles}
		if err := rig.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("PointShadowTiles %s: err = %v, want ErrInvalidLight", name, err)
		}
	}

	// ClusterLight.ShadowTile accepts 0..3 for point lights and rejects out-of-range tiles.
	cl := render3d.NewPointClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3One(), 10, 8)
	cl.ShadowTile = 3
	if err := cl.Validate(); err != nil {
		t.Errorf("point ClusterLight.ShadowTile=3 unexpected err: %v", err)
	}
	cl.ShadowTile = render3d.MaxShadowedPointLights
	if err := cl.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
		t.Errorf("point ClusterLight.ShadowTile=%d err = %v, want ErrInvalidClusterLight", cl.ShadowTile, err)
	}

	// Encode layout and zero allocations.
	u, err := render3d.NewPointShadowAtlasUniform(five[:4], render3d.PointShadowConfig{
		FaceResolution: 64,
		DepthBias:      0.002,
		NormalBias:     0.02,
		Filter:         render3d.LocalShadowFilterPCFSoft,
	})
	if err != nil {
		t.Fatalf("NewPointShadowAtlasUniform(4): %v", err)
	}
	wantRects := [4]math3d.Vec4{
		{X: 0, Y: 0, Z: 0.5, W: 0.5},
		{X: 0.5, Y: 0, Z: 0.5, W: 0.5},
		{X: 0, Y: 0.5, Z: 0.5, W: 0.5},
		{X: 0.5, Y: 0.5, Z: 0.5, W: 0.5},
	}
	for i := range 4 {
		if u.Tiles[i].UVRect != wantRects[i] {
			t.Errorf("tile %d UVRect = %v, want %v", i, u.Tiles[i].UVRect, wantRects[i])
		}
	}
	var dst [render3d.PointShadowAtlasUniformSize]byte
	if allocs := testing.AllocsPerRun(50, func() { _ = u.Encode(dst[:]) }); allocs != 0 {
		t.Errorf("PointShadowAtlasUniform.Encode allocated %v times, want 0", allocs)
	}
}

func TestPointShadowAtlasFourLightsGPUAndCPUReference(t *testing.T) {
	const w, h = 160, 160
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cfg := render3d.PointShadowConfig{
		FaceResolution: 64,
		Near:           0.1,
		Far:            15,
		DepthBias:      0.004,
		NormalBias:     0.04,
		Filter:         render3d.LocalShadowFilterHard,
		MaxLights:      4,
	}
	atlas, err := render3d.NewPointShadowAtlas(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewPointShadowAtlas: %v", err)
	}
	defer func() { _ = atlas.Close() }()

	// Four distinct point lights in four quadrants, each casting a shadow from a nearby occluder onto the ground plane.
	lights := []render3d.PointLight{
		{Position: math3d.Vec3{X: -3, Y: 2.5, Z: -3}, Color: math3d.Vec3{X: 1, Y: 0.15, Z: 0.15}, Intensity: 25, Range: 12},
		{Position: math3d.Vec3{X: 3, Y: 2.5, Z: -3}, Color: math3d.Vec3{X: 0.15, Y: 1, Z: 0.15}, Intensity: 25, Range: 12},
		{Position: math3d.Vec3{X: -3, Y: 2.5, Z: 3}, Color: math3d.Vec3{X: 0.15, Y: 0.15, Z: 1}, Intensity: 25, Range: 12},
		{Position: math3d.Vec3{X: 3, Y: 2.5, Z: 3}, Color: math3d.Vec3{X: 1, Y: 1, Z: 0.15}, Intensity: 25, Range: 12},
	}
	if err := atlas.Update(dev, lights); err != nil {
		t.Fatalf("atlas.Update: %v", err)
	}
	if atlas.TileCount() != 4 {
		t.Fatalf("TileCount = %d, want 4", atlas.TileCount())
	}

	floorMesh := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 8, 8), false)
	blockerMesh := localShadowUpload(t, nil, dev, "blocker", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 0.7, Y: 0.125, Z: 0.7}), false)

	blockerPos := [4]math3d.Vec3{
		{X: -3, Y: 1.2, Z: -3},
		{X: 3, Y: 1.2, Z: -3},
		{X: -3, Y: 1.2, Z: 3},
		{X: 3, Y: 1.2, Z: 3},
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 11, Z: 0.01}, math3d.DegToRad(50), 1, 0.5, 30)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	camBuf.WriteCamera(cam)

	rig := render3d.LightRig{
		Point:            lights,
		PointShadowTiles: []int32{0, 1, 2, 3},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "pt-atlas-lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer func() { _ = lightBuf.Close() }()

	draws := localShadowDrawBuffers(t, nil, dev, false, []*render3d.GPUMesh{floorMesh}, []render3d.PBRDrawUniform{
		render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
	})

	pipe, err := render3d.NewLitPBRPointShadowAtlasPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), atlas.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPointShadowAtlasPipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	enc := dev.BeginEncoder()
	for tile := range uint32(4) {
		for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
			pass := atlas.BeginTileFacePass(dev, enc, tile, face)
			if pass == nil {
				t.Fatalf("BeginTileFacePass(%d, %d) returned nil", tile, face)
			}
			for _, bp := range blockerPos {
				atlas.DrawCaster(pass, blockerMesh, math3d.Translate(bp))
			}
			pass.End()
		}
	}
	mp := localShadowMainPass(enc)
	localShadowDrawReceivers(mp, pipe, camBuf, lightBuf, atlas.BindGroup(), draws)
	mp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	// Verify CPU reference against GPU depth atlas readback for all 4 tiles.
	depth := localShadowTestReadDepth(t, dev, atlas.DepthTexture(), atlas.AtlasWidth(), atlas.AtlasHeight())
	up := math3d.Vec3Up()
	for i, bp := range blockerPos {
		under := math3d.Vec3{X: bp.X, Y: 0, Z: bp.Z}
		vis := render3d.EvaluatePointShadowAtlas(atlas.Uniforms(), depth, atlas.AtlasWidth(), atlas.AtlasHeight(), under, up)
		if !(vis[i] <= 0.1) {
			t.Errorf("tile %d under blocker %v: vis=%v, want shadowed (< 0.1)", i, under, vis)
		}
		unblocked := math3d.Vec3{X: bp.X * 0.4, Y: 0, Z: bp.Z * 0.4}
		visLit := render3d.EvaluatePointShadowAtlas(atlas.Uniforms(), depth, atlas.AtlasWidth(), atlas.AtlasHeight(), unblocked, up)
		if !(visLit[i] >= 0.9) {
			t.Errorf("tile %d unblocked point %v: vis=%v, want lit (> 0.9)", i, unblocked, visLit)
		}
	}

	// Verify GPU rendered pixels match CPU reference and show distinct shadows for all 4 lights.
	img := sr.Image()
	for i, bp := range blockerPos {
		sh, _, _, ok := localShadowTestSamplePixel(img, cam, math3d.Vec3{X: bp.X, Y: 0, Z: bp.Z})
		if !ok {
			t.Fatalf("point %d shadow probe not visible", i)
		}
		lit, _, _, ok := localShadowTestSamplePixel(img, cam, math3d.Vec3{X: bp.X * 0.45, Y: 0, Z: bp.Z * 0.45})
		if !ok {
			t.Fatalf("point %d lit probe not visible", i)
		}
		switch i {
		case 0:
			if int(lit[0]) <= int(sh[0])+20 {
				t.Errorf("light 0 (red) not visibly shadowed: sh=%v lit=%v", sh, lit)
			}
		case 1:
			if int(lit[1]) <= int(sh[1])+20 {
				t.Errorf("light 1 (green) not visibly shadowed: sh=%v lit=%v", sh, lit)
			}
		case 2:
			if int(lit[2]) <= int(sh[2])+20 {
				t.Errorf("light 2 (blue) not visibly shadowed: sh=%v lit=%v", sh, lit)
			}
		case 3:
			if int(lit[0])+int(lit[1]) <= int(sh[0])+int(sh[1])+30 {
				t.Errorf("light 3 (yellow) not visibly shadowed: sh=%v lit=%v", sh, lit)
			}
		}
	}

	// Verify clustered point light ShadowTile shading matches CPU reference.
	cl := render3d.NewPointClusterLight(lights[2].Position, lights[2].Color, lights[2].Intensity, lights[2].Range)
	cl.ShadowTile = 2
	visBlocked := render3d.LightVisibility{Directional0: 1, PointTiles: []float32{1, 1, 0, 1}}
	visOpen := render3d.LightVisibility{Directional0: 1, PointTiles: []float32{1, 1, 1, 1}}
	cBlocked := render3d.ShadeClusteredPointVisibility(math3d.Vec3{X: -3, Y: 0, Z: 3}, up, up, localShadowFloorMat, render3d.LightRig{}, []render3d.ClusterLight{cl}, visBlocked, 0)
	cOpen := render3d.ShadeClusteredPointVisibility(math3d.Vec3{X: -3, Y: 0, Z: 3}, up, up, localShadowFloorMat, render3d.LightRig{}, []render3d.ClusterLight{cl}, visOpen, 0)
	if !(cBlocked.Z < cOpen.Z*0.1) || !(cOpen.Z > 0.1) {
		t.Errorf("clustered point ShadowTile=2 mismatch: blocked=%v open=%v", cBlocked, cOpen)
	}
}

func TestPointShadowAtlasSoftFiltersAndLifecycleGuards(t *testing.T) {
	// Nil-receiver safety.
	var nilAtlas *render3d.PointShadowAtlas
	if nilAtlas.Valid() || nilAtlas.TileCount() != 0 || nilAtlas.MaxLights() != 0 || nilAtlas.AtlasWidth() != 0 || nilAtlas.AtlasHeight() != 0 || nilAtlas.ByteSize() != 0 {
		t.Fatal("nil PointShadowAtlas accessors should return zero/false")
	}
	if err := nilAtlas.Close(); err != nil {
		t.Fatalf("nilAtlas.Close(): %v", err)
	}
	if nilAtlas.BeginTileFacePass(nil, nil, 0, 0) != nil {
		t.Fatal("nilAtlas.BeginTileFacePass should return nil")
	}
	if nilAtlas.DrawCaster(nil, nil, math3d.Mat4Identity()) {
		t.Fatal("nilAtlas.DrawCaster should return false")
	}

	// Nil device & disposed scope guards.
	if _, err := render3d.NewPointShadowAtlas(nil, nil, render3d.DefaultPointShadowConfig()); err == nil {
		t.Fatal("NewPointShadowAtlas(nil dev) succeeded, want error")
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.NewPointShadowAtlas(disposed, dev, render3d.DefaultPointShadowConfig()); err == nil {
		t.Fatal("NewPointShadowAtlas(disposed scope) succeeded, want error")
	}

	// Compile & verify PCFSoft and PCSS filters on PointShadowAtlas + zero leaks on Close().
	for _, filter := range []render3d.LocalShadowFilter{render3d.LocalShadowFilterPCFSoft, render3d.LocalShadowFilterPCSS} {
		cfg := render3d.PointShadowConfig{
			FaceResolution: 32,
			Filter:         filter,
			LightRadius:    0.35,
			MaxLights:      2,
		}
		a, err := render3d.NewPointShadowAtlas(nil, dev, cfg)
		if err != nil {
			t.Fatalf("NewPointShadowAtlas(%v): %v", filter, err)
		}
		if !a.Valid() || a.ByteSize() == 0 {
			t.Fatalf("atlas invalid for filter %v", filter)
		}
		pt := render3d.PointLight{Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3One(), Intensity: 10, Range: 10}
		if err := a.Update(dev, []render3d.PointLight{pt}); err != nil {
			t.Fatalf("atlas.Update(%v): %v", filter, err)
		}
		if err := a.Close(); err != nil {
			t.Fatalf("atlas.Close(%v): %v", filter, err)
		}
		if a.Valid() {
			t.Fatalf("atlas still valid after Close(%v)", filter)
		}
		if err := a.Close(); err != nil {
			t.Fatalf("second atlas.Close(%v): %v", filter, err)
		}
	}

	// Verify nil-device guard returns gpu.ErrDeviceLost.
	if _, err := render3d.NewPointShadowAtlas(nil, nil, render3d.DefaultPointShadowConfig()); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewPointShadowAtlas(nil dev) = %v, want gpu.ErrDeviceLost", err)
	}
	if _, err := render3d.NewLitPBRPointShadowAtlasPipeline(nil, nil, nil, nil, nil, nil, gpu.FormatDepth24Plus); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewLitPBRPointShadowAtlasPipeline(nil dev) = %v, want gpu.ErrDeviceLost", err)
	}
}
