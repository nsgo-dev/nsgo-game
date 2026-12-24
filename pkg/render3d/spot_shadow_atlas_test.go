package render3d_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSpotShadowAtlasValidationAndUniformLayout(t *testing.T) {
	if render3d.MaxShadowedSpotLights != 4 {
		t.Fatalf("MaxShadowedSpotLights = %d, want 4", render3d.MaxShadowedSpotLights)
	}
	if render3d.SpotShadowAtlasTileSize != 112 {
		t.Fatalf("SpotShadowAtlasTileSize = %d, want 112", render3d.SpotShadowAtlasTileSize)
	}
	if render3d.SpotShadowAtlasUniformSize != 464 {
		t.Fatalf("SpotShadowAtlasUniformSize = %d, want 464", render3d.SpotShadowAtlasUniformSize)
	}

	// Empty lights list produces a valid uniform with TileCount 0.
	emptyU, err := render3d.NewSpotShadowAtlasUniform(nil, render3d.DefaultSpotShadowConfig())
	if err != nil {
		t.Fatalf("NewSpotShadowAtlasUniform(nil): %v", err)
	}
	if emptyU.TileCount != 0 {
		t.Fatalf("empty TileCount = %d, want 0", emptyU.TileCount)
	}

	// More than MaxShadowedSpotLights is rejected.
	five := make([]render3d.SpotLight, render3d.MaxShadowedSpotLights+1)
	for i := range five {
		five[i] = localShadowTestSpot
	}
	if _, err := render3d.NewSpotShadowAtlasUniform(five, render3d.DefaultSpotShadowConfig()); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Fatalf("5 spot lights err = %v, want ErrInvalidLocalShadow", err)
	}

	// Invalid config (NaN/negative) and invalid spot (cone too wide, range <= near) are rejected.
	for name, cfg := range map[string]render3d.SpotShadowConfig{
		"nan-near":          {Near: float32(math.NaN())},
		"inf-far":           {Far: float32(math.Inf(1))},
		"negative-bias":     {DepthBias: -0.01},
		"negative-normal":   {NormalBias: -0.01},
		"far-not-past-near": {Near: 5, Far: 5},
		"too-many-casters":  {MaxCasters: render3d.MaxLocalShadowCasters + 1},
	} {
		if _, err := render3d.NewSpotShadowAtlasUniform(five[:1], cfg); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
			t.Errorf("%s: err = %v, want ErrInvalidLocalShadow", name, err)
		}
	}
	wideSpot := localShadowTestSpot
	wideSpot.OuterConeAngle = math.Pi / 2
	if _, err := render3d.NewSpotShadowAtlasUniform([]render3d.SpotLight{wideSpot}, render3d.DefaultSpotShadowConfig()); !errors.Is(err, render3d.ErrInvalidLocalShadow) {
		t.Errorf("wide cone err = %v, want ErrInvalidLocalShadow", err)
	}
	badSpot := localShadowTestSpot
	badSpot.Intensity = -1
	if _, err := render3d.NewSpotShadowAtlasUniform([]render3d.SpotLight{badSpot}, render3d.DefaultSpotShadowConfig()); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("negative intensity err = %v, want ErrInvalidLight", err)
	}

	// LightRig.SpotShadowTiles validation.
	for name, tiles := range map[string][]int32{
		"too-many":     make([]int32, render3d.MaxSpotLights+1),
		"below-minus1": {-2},
		"at-limit":     {render3d.MaxShadowedSpotLights},
	} {
		rig := render3d.LightRig{Spot: []render3d.SpotLight{localShadowTestSpot}, SpotShadowTiles: tiles}
		if err := rig.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("SpotShadowTiles %s: err = %v, want ErrInvalidLight", name, err)
		}
	}

	// ClusterLight.ShadowTile validation.
	for _, tile := range []int32{-2, render3d.MaxShadowedSpotLights, 99} {
		cl := render3d.NewSpotClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3{Y: -1}, math3d.Vec3One(), 10, 8, 0.2, 0.5)
		cl.ShadowTile = tile
		if err := cl.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
			t.Errorf("ClusterLight.ShadowTile=%d err = %v, want ErrInvalidClusterLight", tile, err)
		}
	}
	if cl := render3d.NewSpotClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3{Y: -1}, math3d.Vec3One(), 10, 8, 0.2, 0.5); cl.ShadowTile != -1 {
		t.Errorf("NewSpotClusterLight default ShadowTile = %d, want -1", cl.ShadowTile)
	}
	if cl := render3d.NewPointClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3One(), 10, 8); cl.ShadowTile != -1 {
		t.Errorf("NewPointClusterLight default ShadowTile = %d, want -1", cl.ShadowTile)
	}
	if cl, err := render3d.ClusterLightFromSpot(localShadowTestSpot); err != nil || cl.ShadowTile != -1 {
		t.Errorf("ClusterLightFromSpot ShadowTile = %d, err = %v, want -1, nil", cl.ShadowTile, err)
	}

	// Encode layout and zero allocations.
	u, err := render3d.NewSpotShadowAtlasUniform(five[:4], render3d.SpotShadowConfig{Resolution: 256, DepthBias: 0.002, NormalBias: 0.03, Filter: render3d.LocalShadowFilterPCF3x3})
	if err != nil {
		t.Fatalf("NewSpotShadowAtlasUniform(4): %v", err)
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
		if u.Tiles[i].Strength != 1 {
			t.Errorf("tile %d default Strength = %v, want 1", i, u.Tiles[i].Strength)
		}
	}
	var dst [render3d.SpotShadowAtlasUniformSize]byte
	if allocs := testing.AllocsPerRun(50, func() { _ = u.Encode(dst[:]) }); allocs != 0 {
		t.Errorf("SpotShadowAtlasUniform.Encode allocs = %v, want 0", allocs)
	}

	// Nil receiver safety.
	var nilAtlas *render3d.SpotShadowAtlas
	if nilAtlas.Valid() || nilAtlas.TileCount() != 0 || nilAtlas.ByteSize() != 0 || nilAtlas.Close() != nil {
		t.Error("nil SpotShadowAtlas methods returned unexpected non-zero values")
	}
	if nilAtlas.BeginTilePass(nil, nil, 0) != nil || nilAtlas.DrawCaster(nil, nil, math3d.Mat4Identity()) {
		t.Error("nil SpotShadowAtlas pass methods should fail safely")
	}
	if _, err := render3d.NewSpotShadowAtlas(nil, nil, render3d.DefaultSpotShadowConfig()); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewSpotShadowAtlas(nil dev) = %v, want ErrDeviceLost", err)
	}
}

func fourSpotAtlasTestLights() []render3d.SpotLight {
	mk := func(pos, target, color math3d.Vec3) render3d.SpotLight {
		return render3d.SpotLight{
			Position:       pos,
			Direction:      target.Sub(pos),
			Color:          color,
			Intensity:      26,
			Range:          12,
			InnerConeAngle: math3d.DegToRad(18),
			OuterConeAngle: math3d.DegToRad(36),
		}
	}
	return []render3d.SpotLight{
		mk(math3d.Vec3{X: -3.2, Y: 3.4, Z: 2.2}, math3d.Vec3{X: -1.6, Y: 0, Z: 0.6}, math3d.Vec3{X: 1.0, Y: 0.35, Z: 0.25}),
		mk(math3d.Vec3{X: 3.2, Y: 3.4, Z: 2.2}, math3d.Vec3{X: 1.6, Y: 0, Z: 0.6}, math3d.Vec3{X: 0.25, Y: 1.0, Z: 0.35}),
		mk(math3d.Vec3{X: -3.2, Y: 3.4, Z: -2.6}, math3d.Vec3{X: -1.6, Y: 0, Z: -1.0}, math3d.Vec3{X: 0.3, Y: 0.55, Z: 1.0}),
		mk(math3d.Vec3{X: 3.2, Y: 3.4, Z: -2.6}, math3d.Vec3{X: 1.6, Y: 0, Z: -1.0}, math3d.Vec3{X: 1.0, Y: 0.85, Z: 0.25}),
	}
}

func TestSpotShadowAtlasMatchesCPUReferenceForFourSpots(t *testing.T) {
	const tileRes = 96
	lights := fourSpotAtlasTestLights()
	pillarCenters := [4]math3d.Vec3{
		{X: -2.0, Y: 0.6, Z: 1.0},
		{X: 2.0, Y: 0.6, Z: 1.0},
		{X: -2.0, Y: 0.6, Z: -1.4},
		{X: 2.0, Y: 0.6, Z: -1.4},
	}

	for _, filter := range []render3d.LocalShadowFilter{render3d.LocalShadowFilterPCF3x3, render3d.LocalShadowFilterHard} {
		t.Run(filter.String(), func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(localShadowTestWidth, localShadowTestHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			t.Cleanup(func() { _ = camBuf.Close() })

			rig := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.03},
				Spot:    lights,
			}
			lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "atlas-lights"})
			if err != nil {
				t.Fatalf("NewLightBuffer: %v", err)
			}
			t.Cleanup(func() { _ = lightBuf.Close() })

			atlas, err := render3d.NewSpotShadowAtlas(nil, dev, render3d.SpotShadowConfig{
				Resolution: tileRes,
				Near:       0.2,
				DepthBias:  0.002,
				NormalBias: 0.02,
				Filter:     filter,
				Label:      "test.spot_atlas",
			})
			if err != nil {
				t.Fatalf("NewSpotShadowAtlas: %v", err)
			}
			t.Cleanup(func() { _ = atlas.Close() })
			if atlas.AtlasWidth() != tileRes*2 || atlas.AtlasHeight() != tileRes*2 {
				t.Fatalf("atlas size = %dx%d, want %dx%d", atlas.AtlasWidth(), atlas.AtlasHeight(), tileRes*2, tileRes*2)
			}

			floor := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 5, 5), false)
			unitBox := localShadowUpload(t, nil, dev, "box", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}), false)

			meshes := []*render3d.GPUMesh{floor}
			uniforms := []render3d.PBRDrawUniform{render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat)}
			var models [4]math3d.Mat4
			for i, c := range pillarCenters {
				models[i] = math3d.Translate(c).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))
				meshes = append(meshes, unitBox)
				uniforms = append(uniforms, render3d.NewPBRDrawUniform(models[i], localShadowPillarMat))
			}
			draws := localShadowDrawBuffers(t, nil, dev, false, meshes, uniforms)

			litPipe, err := render3d.NewLitPBRSpotShadowAtlasPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), atlas.Layout(), gpu.FormatDepth24Plus)
			if err != nil {
				t.Fatalf("NewLitPBRSpotShadowAtlasPipeline: %v", err)
			}
			t.Cleanup(func() { _ = litPipe.Close() })

			if err := atlas.Update(dev, lights); err != nil {
				t.Fatalf("atlas.Update: %v", err)
			}
			if atlas.TileCount() != 4 {
				t.Fatalf("TileCount = %d, want 4", atlas.TileCount())
			}

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 6.5}, math3d.DegToRad(50), float32(localShadowTestWidth)/float32(localShadowTestHeight), 0.1, 40)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -0.2}, math3d.Vec3Up())
			camBuf.WriteCamera(cam)

			enc := dev.BeginEncoder()
			for tile := range atlas.TileCount() {
				sp := atlas.BeginTilePass(dev, enc, tile)
				if sp == nil {
					t.Fatalf("BeginTilePass(%d) returned nil", tile)
				}
				for _, m := range models {
					if !atlas.DrawCaster(sp, unitBox, m) {
						t.Fatalf("DrawCaster tile %d returned false", tile)
					}
				}
				sp.End()
			}
			mp := localShadowMainPass(enc)
			localShadowDrawReceivers(mp, litPipe, camBuf, lightBuf, atlas.BindGroup(), draws)
			mp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}

			depth := localShadowTestReadDepth(t, dev, atlas.DepthTexture(), atlas.AtlasWidth(), atlas.AtlasHeight())
			atlasU := atlas.Uniforms()
			up := math3d.Vec3Up()

			// For each of the 4 spotlights, verify both a shadowed point behind its pillar and a lit point in front of its pillar match the CPU reference ShadePointVisibility within tolerance.
			for i, l := range lights {
				c := pillarCenters[i]
				// Direction from light to pillar base projected onto floor (y=0).
				ray := math3d.Vec3{X: c.X - l.Position.X, Z: c.Z - l.Position.Z}.Norm()
				shadowPt := math3d.Vec3{X: c.X + ray.X*0.75, Y: 0, Z: c.Z + ray.Z*0.75}
				litPt := math3d.Vec3{X: c.X - ray.X*0.85, Y: 0, Z: c.Z - ray.Z*0.85}

				shVis := render3d.EvaluateSpotShadowAtlas(atlasU, depth, tileRes, shadowPt, up)
				if !(shVis[i] <= 0.15) {
					t.Errorf("spot %d shadowed probe %v: CPU vis[%d] = %.3f, want <= 0.15", i, shadowPt, i, shVis[i])
				}
				litVis := render3d.EvaluateSpotShadowAtlas(atlasU, depth, tileRes, litPt, up)
				if !(litVis[i] >= 0.85) {
					t.Errorf("spot %d lit probe %v: CPU vis[%d] = %.3f, want >= 0.85", i, litPt, i, litVis[i])
				}

				for _, tc := range []struct {
					label string
					pt    math3d.Vec3
					vis   [render3d.MaxShadowedSpotLights]float32
				}{
					{"shadowed", shadowPt, shVis},
					{"lit", litPt, litVis},
				} {
					want := localShadowExpected(cam, tc.pt, up, localShadowFloorMat, rig, render3d.LightVisibility{
						Directional0: 1,
						Point0:       1,
						SpotTiles:    tc.vis[:],
					})
					got, px, py, ok := localShadowTestSamplePixel(sr.Image(), cam, tc.pt)
					if !ok {
						t.Fatalf("spot %d %s probe %v outside view", i, tc.label, tc.pt)
					}
					if diff := localShadowTestRGBDiff(got, want); diff > 10 {
						t.Errorf("spot %d %s at (%d,%d): GPU=%v vs CPU=%v (max diff %d)", i, tc.label, px, py, got, want, diff)
					}
				}
			}
		})
	}
}

// TestSpotShadowAtlasClusteredLocalLightSamplesTile places more than MaxSpotLights (8) spots in one frame: 8 unshadowed spots in LightRig.Spot plus 2 shadowed spots in the clustered local light list with ShadowTile 0 and 1, verifying both clustered and fallback shaders sample their atlas tiles and match ShadeClusteredPointVisibility.
func TestSpotShadowAtlasClusteredLocalLightSamplesTile(t *testing.T) {
	const tileRes = 96
	clusteredSpotWGSL := func(sys *render3d.ClusteredLightSystem) string {
		return render3d.CameraWGSL +
			render3d.LightWGSL + "\n" +
			sys.LocalBindingsWGSL(render3d.LightGroup, 3) + "\n" +
			render3d.SpotShadowAtlasWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	let spot_vis = sample_spot_shadow_atlas(in.world_pos, in.world_normal);
	let lit = shade_pbr_clustered_layered_spots(
		in.world_pos,
		in.world_normal,
		view_dir,
		pbr_draw.base_color.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		1.0,
		1.0,
		spot_vis,
		in.clip,
		pbr_draw.visibility.x,
	) + pbr_draw.emissive.rgb;
	return vec4<f32>(linear_to_srgb(lit), pbr_draw.base_color.a);
}
`
	}

	// Fill all MaxSpotLights (8) rig slots with dim unshadowed spots far off to the sides so the two bright shadowed spots MUST live in the clustered local light list (total = 10 > MaxSpotLights).
	rigSpots := make([]render3d.SpotLight, render3d.MaxSpotLights)
	rigTiles := make([]int32, render3d.MaxSpotLights)
	for i := range rigSpots {
		rigSpots[i] = render3d.SpotLight{
			Position:       math3d.Vec3{X: 20 + float32(i)*2, Y: 4, Z: 0},
			Direction:      math3d.Vec3{Y: -1},
			Color:          math3d.Vec3One(),
			Intensity:      0.5,
			Range:          3,
			InnerConeAngle: 0.2,
			OuterConeAngle: 0.4,
		}
		rigTiles[i] = -1
	}

	shadowSpots := []render3d.SpotLight{
		{
			Position:       math3d.Vec3{X: -2.2, Y: 3.2, Z: 1.6},
			Direction:      math3d.Vec3{X: 0.9, Y: -3.2, Z: -1.6},
			Color:          math3d.Vec3{X: 1.0, Y: 0.9, Z: 0.8},
			Intensity:      28,
			Range:          12,
			InnerConeAngle: math3d.DegToRad(18),
			OuterConeAngle: math3d.DegToRad(38),
		},
		{
			Position:       math3d.Vec3{X: 2.2, Y: 3.2, Z: 1.6},
			Direction:      math3d.Vec3{X: -0.9, Y: -3.2, Z: -1.6},
			Color:          math3d.Vec3{X: 0.8, Y: 0.9, Z: 1.0},
			Intensity:      28,
			Range:          12,
			InnerConeAngle: math3d.DegToRad(18),
			OuterConeAngle: math3d.DegToRad(38),
		},
	}
	var clusterLights []render3d.ClusterLight
	for i, s := range shadowSpots {
		cl, err := render3d.ClusterLightFromSpot(s)
		if err != nil {
			t.Fatalf("ClusterLightFromSpot(%d): %v", i, err)
		}
		cl.ShadowTile = int32(i)
		clusterLights = append(clusterLights, cl)
	}

	pillarCenters := [2]math3d.Vec3{
		{X: -1.5, Y: 0.6, Z: 0.4},
		{X: 1.5, Y: 0.6, Z: 0.4},
	}

	for _, tc := range []struct {
		name          string
		forceFallback bool
	}{
		{"clustered", false},
		{"fallback", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(localShadowTestWidth, localShadowTestHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			t.Cleanup(func() { _ = camBuf.Close() })

			sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.ClusterConfig{
				ForceFallback: tc.forceFallback,
				Label:         "clustered-spot-shadow-" + tc.name,
			})
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			t.Cleanup(func() { _ = sys.Close() })
			if sys.IsFallback() != tc.forceFallback {
				t.Fatalf("IsFallback = %v, want %v", sys.IsFallback(), tc.forceFallback)
			}

			atlas, err := render3d.NewSpotShadowAtlas(nil, dev, render3d.SpotShadowConfig{
				Resolution: tileRes,
				Near:       0.2,
				DepthBias:  0.002,
				NormalBias: 0.02,
				Filter:     render3d.LocalShadowFilterPCF3x3,
			})
			if err != nil {
				t.Fatalf("NewSpotShadowAtlas: %v", err)
			}
			t.Cleanup(func() { _ = atlas.Close() })

			floor := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 5, 5), false)
			unitBox := localShadowUpload(t, nil, dev, "box", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}), false)
			m0 := math3d.Translate(pillarCenters[0]).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))
			m1 := math3d.Translate(pillarCenters[1]).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))
			draws := localShadowDrawBuffers(t, nil, dev, false,
				[]*render3d.GPUMesh{floor, unitBox, unitBox},
				[]render3d.PBRDrawUniform{
					render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
					render3d.NewPBRDrawUniform(m0, localShadowPillarMat),
					render3d.NewPBRDrawUniform(m1, localShadowPillarMat),
				})

			mod, err := gpu.CompileWGSL(clusteredSpotWGSL(sys))
			if err != nil {
				t.Fatalf("CompileWGSL: %v", err)
			}
			pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         "clustered.spot_atlas." + tc.name,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), sys.Layout(), draws[0].buf.Layout(), atlas.Layout()},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
				Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
			})
			if err != nil {
				t.Fatalf("CreatePipeline: %v", err)
			}
			t.Cleanup(func() { _ = pipe.Close() })

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5.2, Z: 5.5}, math3d.DegToRad(48), float32(localShadowTestWidth)/float32(localShadowTestHeight), 0.1, 40)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0.2, Z: 0}, math3d.Vec3Up())
			camBuf.WriteCamera(cam)

			rig := render3d.LightRig{
				Ambient:         render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.03},
				Spot:            rigSpots,
				SpotShadowTiles: rigTiles,
			}
			if _, err := sys.UpdateCamera(dev, cam, localShadowTestWidth, localShadowTestHeight, rig, clusterLights); err != nil {
				t.Fatalf("sys.UpdateCamera: %v", err)
			}
			if err := atlas.Update(dev, shadowSpots); err != nil {
				t.Fatalf("atlas.Update: %v", err)
			}

			enc := dev.BeginEncoder()
			for tile := range atlas.TileCount() {
				sp := atlas.BeginTilePass(dev, enc, tile)
				atlas.DrawCaster(sp, unitBox, m0)
				atlas.DrawCaster(sp, unitBox, m1)
				sp.End()
			}
			mp := localShadowMainPass(enc)
			mp.SetPipeline(pipe)
			mp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			sys.Bind(mp)
			mp.SetBindGroup(render3d.LocalShadowGroup, atlas.BindGroup())
			for _, d := range draws {
				mp.SetBindGroup(render3d.PBRDrawGroup, d.buf.BindGroup())
				d.mesh.Draw(mp)
			}
			mp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}

			depth := localShadowTestReadDepth(t, dev, atlas.DepthTexture(), atlas.AtlasWidth(), atlas.AtlasHeight())
			atlasU := atlas.Uniforms()
			up := math3d.Vec3Up()
			for i, s := range shadowSpots {
				c := pillarCenters[i]
				ray := math3d.Vec3{X: c.X - s.Position.X, Z: c.Z - s.Position.Z}.Norm()
				shadowPt := math3d.Vec3{X: c.X + ray.X*0.7, Y: 0, Z: c.Z + ray.Z*0.7}
				litPt := math3d.Vec3{X: c.X - ray.X*0.75, Y: 0, Z: c.Z - ray.Z*0.75}

				shVis := render3d.EvaluateSpotShadowAtlas(atlasU, depth, tileRes, shadowPt, up)
				if !(shVis[i] <= 0.15) {
					t.Errorf("%s spot %d shadow probe %v: CPU vis[%d]=%.3f, want <= 0.15", tc.name, i, shadowPt, i, shVis[i])
				}
				shPx, _, _, ok := localShadowTestSamplePixel(sr.Image(), cam, shadowPt)
				if !ok {
					t.Fatalf("shadow probe %v outside view", shadowPt)
				}
				litPx, _, _, ok := localShadowTestSamplePixel(sr.Image(), cam, litPt)
				if !ok {
					t.Fatalf("lit probe %v outside view", litPt)
				}
				if int(litPx[0])+int(litPx[1])+int(litPx[2]) < int(shPx[0])+int(shPx[1])+int(shPx[2])+120 {
					t.Errorf("%s clustered spot %d lacks shadow contrast: lit=%v shadow=%v", tc.name, i, litPx, shPx)
				}

				wantSh := localShadowTestColorToRGB8(render3d.LinearToSRGB(render3d.ShadeClusteredPointVisibility(
					shadowPt, up, cam.Pos.Sub(shadowPt), localShadowFloorMat, rig, clusterLights,
					render3d.LightVisibility{Directional0: 1, Point0: 1, SpotTiles: shVis[:]},
					scene3d.LayerDefault,
				)))
				if diff := localShadowTestRGBDiff(shPx, wantSh); diff > 10 {
					t.Errorf("%s clustered spot %d shadow GPU=%v vs CPU=%v (diff %d)", tc.name, i, shPx, wantSh, diff)
				}
			}
		})
	}
}

func TestSpotShadowAtlasGPUViewFullAndNoGPUComputeAndGLES(t *testing.T) {
	// Verify WebGL 2 / GLES 3.0 shader translation succeeds for both LitPBRSpotShadowAtlasWGSL and a fallback clustered + spot atlas shader.
	fallbackClusterSpotWGSL := render3d.CameraWGSL +
		render3d.ClusteredFallbackBindingsWGSL + "\n" +
		render3d.SpotShadowAtlasWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}
@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
struct VIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>, }
struct VOut { @builtin(position) clip: vec4<f32>, @location(0) world_pos: vec3<f32>, @location(1) world_normal: vec3<f32>, }
@vertex fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	let w = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * w;
	out.world_pos = w.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}
@fragment fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let v = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	let sv = sample_spot_shadow_atlas(in.world_pos, in.world_normal);
	let lit = shade_pbr_clustered_layered_spots(in.world_pos, in.world_normal, v, pbr_draw.base_color.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0, 1.0, sv, in.clip, pbr_draw.visibility.x);
	return vec4<f32>(linear_to_srgb(lit), pbr_draw.base_color.a);
}
`
	for name, src := range map[string]string{
		"LitPBRSpotShadowAtlasWGSL": render3d.LitPBRSpotShadowAtlasWGSL,
		"FallbackClusterSpotAtlas":  fallbackClusterSpotWGSL,
	} {
		mod, err := gpu.CompileWGSL(src)
		if err != nil {
			t.Fatalf("%s CompileWGSL: %v", name, err)
		}
		ps, err := gpu.TranslateShaderModule(mod)
		if err != nil {
			t.Fatalf("%s TranslateShaderModule: %v", name, err)
		}
		if ps.GLESError != nil || ps.GLESFragment == "" || ps.GLESVertex == "" {
			t.Errorf("%s GLES 3 / WebGL 2 translation failed: err=%v", name, ps.GLESError)
		}
		if ps.GLSLError != nil || ps.MSLError != nil || ps.HLSLError != nil || ps.WGSLError != nil {
			t.Errorf("%s backend translation errors: GLSL=%v MSL=%v HLSL=%v WGSL=%v", name, ps.GLSLError, ps.MSLError, ps.HLSLError, ps.WGSLError)
		}
	}

	// Render with gpu.View on both Full and NoGPUCompute profiles and verify device-loss recovery.
	lights := fourSpotAtlasTestLights()[:2]
	pillar0 := math3d.Translate(math3d.Vec3{X: -2.0, Y: 0.6, Z: 1.0}).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))
	pillar1 := math3d.Translate(math3d.Vec3{X: 2.0, Y: 0.6, Z: 1.0}).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))

	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			var (
				dev     *gpu.Device
				camBuf  *render3d.CameraBuffer
				lBuf    *render3d.GPULightBuffer
				atlas   *render3d.SpotShadowAtlas
				litPipe *gpu.Pipeline
				floor   *render3d.GPUMesh
				box     *render3d.GPUMesh
				draws   []localShadowDraw
			)
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5.5, Z: 6.0}, math3d.DegToRad(50), float32(localShadowTestWidth)/float32(localShadowTestHeight), 0.1, 40)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0.5}, math3d.Vec3Up())
			rig := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.03},
				Spot:    lights,
			}

			opts := append([]nsgotest.Option{nsgotest.Size(localShadowTestWidth, localShadowTestHeight), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "spot-atlas-view",
					Style:       core.Style{Width: core.Pt(localShadowTestWidth), Height: core.Pt(localShadowTestHeight)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						dev = d
						var err error
						if camBuf == nil {
							camBuf, err = render3d.NewCameraBuffer(cx, d)
							if err != nil {
								t.Fatalf("NewCameraBuffer: %v", err)
							}
							lBuf, err = render3d.NewLightBuffer(cx, d, rig, render3d.LightBufferOptions{Retained: true})
							if err != nil {
								t.Fatalf("NewLightBuffer: %v", err)
							}
							atlas, err = render3d.NewSpotShadowAtlas(cx, d, render3d.SpotShadowConfig{
								Resolution: 64,
								Near:       0.2,
								DepthBias:  0.002,
								NormalBias: 0.02,
								Filter:     render3d.LocalShadowFilterPCF3x3,
								Retained:   true,
							})
							if err != nil {
								t.Fatalf("NewSpotShadowAtlas: %v", err)
							}
							floor = localShadowUpload(t, cx, d, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 5, 5), true)
							box = localShadowUpload(t, cx, d, "box", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}), true)
							draws = localShadowDrawBuffers(t, cx, d, true,
								[]*render3d.GPUMesh{floor, box, box},
								[]render3d.PBRDrawUniform{
									render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
									render3d.NewPBRDrawUniform(pillar0, localShadowPillarMat),
									render3d.NewPBRDrawUniform(pillar1, localShadowPillarMat),
								})
						}
						litPipe, err = render3d.NewLitPBRSpotShadowAtlasPipeline(cx, d, camBuf.Layout(), lBuf.Layout(), draws[0].buf.Layout(), atlas.Layout(), gpu.FormatDepth24Plus)
						if err != nil {
							t.Fatalf("NewLitPBRSpotShadowAtlasPipeline: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if litPipe == nil {
							return
						}
						camBuf.WriteCamera(cam)
						_ = lBuf.Update(dev, rig)
						if err := atlas.Update(dev, lights); err != nil {
							t.Fatalf("atlas.Update: %v", err)
						}
						for tile := range atlas.TileCount() {
							sp := atlas.BeginTilePass(dev, frame, tile)
							atlas.DrawCaster(sp, box, pillar0)
							atlas.DrawCaster(sp, box, pillar1)
							sp.End()
						}
						mp := frame.BeginRenderPass(gpu.RenderPassDesc{
							Label:            "main",
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: localShadowTestClear}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						localShadowDrawReceivers(mp, litPipe, camBuf, lBuf, atlas.BindGroup(), draws)
						mp.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			img, err := app.GPUReadPixels("id:spot-atlas-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			// Both pillars cast a shadow from their respective spotlight.
			for i, c := range []math3d.Vec3{{X: -2.0, Z: 1.0}, {X: 2.0, Z: 1.0}} {
				l := lights[i]
				ray := math3d.Vec3{X: c.X - l.Position.X, Z: c.Z - l.Position.Z}.Norm()
				shPx, _, _, _ := localShadowTestSamplePixel(img, cam, math3d.Vec3{X: c.X + ray.X*0.75, Z: c.Z + ray.Z*0.75})
				litPx, _, _, _ := localShadowTestSamplePixel(img, cam, math3d.Vec3{X: c.X - ray.X*0.85, Z: c.Z - ray.Z*0.85})
				if int(litPx[0])+int(litPx[1])+int(litPx[2]) < int(shPx[0])+int(shPx[1])+int(shPx[2])+80 {
					t.Errorf("%s spot %d lacks shadow contrast: lit=%v shadow=%v", prof.name, i, litPx, shPx)
				}
			}
		})
	}
}

func TestSpotShadowAtlasPerTileStrengthAndAlphaHash(t *testing.T) {
	const tileRes = 96
	lights := fourSpotAtlasTestLights()[:2]
	pillarCenters := [2]math3d.Vec3{
		{X: -2.0, Y: 0.6, Z: 1.0},
		{X: 2.0, Y: 0.6, Z: 1.0},
	}

	for _, filter := range []render3d.LocalShadowFilter{render3d.LocalShadowFilterHard, render3d.LocalShadowFilterPCF3x3} {
		t.Run(filter.String(), func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(localShadowTestWidth, localShadowTestHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			cfg := render3d.SpotShadowConfig{
				Resolution: tileRes,
				Near:       0.2,
				DepthBias:  0.002,
				NormalBias: 0.02,
				Filter:     filter,
				Label:      "test.spot_atlas_strength",
			}
			atlas, err := render3d.NewSpotShadowAtlas(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewSpotShadowAtlas: %v", err)
			}
			t.Cleanup(func() { _ = atlas.Close() })

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			t.Cleanup(func() { _ = camBuf.Close() })

			rig := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.03},
				Spot:    lights,
			}
			lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "atlas-strength-lights"})
			if err != nil {
				t.Fatalf("NewLightBuffer: %v", err)
			}
			t.Cleanup(func() { _ = lightBuf.Close() })

			floor := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 5, 5), false)
			unitBox := localShadowUpload(t, nil, dev, "box", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}), false)

			var pillarModels [2]math3d.Mat4
			for i, c := range pillarCenters {
				pillarModels[i] = math3d.Translate(c).Mul(math3d.Scale(math3d.Vec3{X: 0.5, Y: 1.2, Z: 0.5}))
			}

			// Tile 0 uses Strength 0.5, tile 1 uses Strength 0.0 (unshadowed).
			u, err := render3d.NewSpotShadowAtlasUniform(lights, cfg)
			if err != nil {
				t.Fatalf("NewSpotShadowAtlasUniform: %v", err)
			}
			u.Tiles[0].Strength = 0.5
			u.Tiles[1].Strength = 0.0
			if err := atlas.UpdateUniform(dev, u); err != nil {
				t.Fatalf("UpdateUniform: %v", err)
			}

			// Floor draw enables AlphaHash with alpha=1.0 so it must NOT be discarded when visibility.y bit 16 is set (#3566).
			floorDraw := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat)
			floorDraw.AlphaHash = true
			draws := localShadowDrawBuffers(t, nil, dev, false,
				[]*render3d.GPUMesh{floor, unitBox, unitBox},
				[]render3d.PBRDrawUniform{
					floorDraw,
					render3d.NewPBRDrawUniform(pillarModels[0], localShadowPillarMat),
					render3d.NewPBRDrawUniform(pillarModels[1], localShadowPillarMat),
				})

			litPipe, err := render3d.NewLitPBRSpotShadowAtlasPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), atlas.Layout(), gpu.FormatDepth24Plus)
			if err != nil {
				t.Fatalf("NewLitPBRSpotShadowAtlasPipeline: %v", err)
			}
			t.Cleanup(func() { _ = litPipe.Close() })

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 6.5}, math3d.DegToRad(50), float32(localShadowTestWidth)/float32(localShadowTestHeight), 0.1, 40)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -0.2}, math3d.Vec3Up())
			camBuf.WriteCamera(cam)

			enc := dev.BeginEncoder()
			for tile := range uint32(len(lights)) {
				sp := atlas.BeginTilePass(dev, enc, tile)
				atlas.DrawCaster(sp, unitBox, pillarModels[0])
				atlas.DrawCaster(sp, unitBox, pillarModels[1])
				sp.End()
			}
			mp := localShadowMainPass(enc)
			localShadowDrawReceivers(mp, litPipe, camBuf, lightBuf, atlas.BindGroup(), draws)
			mp.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}

			atlasDepth := localShadowTestReadDepth(t, dev, atlas.DepthTexture(), atlas.AtlasWidth(), atlas.AtlasHeight())
			up := math3d.Vec3Up()

			// Spot 0 shadow point should have visibility ~0.5 (half-strength shadow) and match CPU reference.
			ray0 := math3d.Vec3{X: pillarCenters[0].X - lights[0].Position.X, Z: pillarCenters[0].Z - lights[0].Position.Z}.Norm()
			sh0 := math3d.Vec3{X: pillarCenters[0].X + ray0.X*0.75, Y: 0, Z: pillarCenters[0].Z + ray0.Z*0.75}
			vis0 := render3d.EvaluateSpotShadowTile(u, atlasDepth, tileRes, 0, sh0, up)
			if !(math.Abs(float64(vis0-0.5)) <= 0.1) {
				t.Errorf("tile 0 shadow vis = %v, want ~0.5", vis0)
			}
			px0, x0, y0, ok0 := localShadowTestSamplePixel(sr.Image(), cam, sh0)
			if !ok0 {
				t.Fatalf("sh0 off-screen")
			}
			visAll0 := render3d.EvaluateSpotShadowAtlas(u, atlasDepth, tileRes, sh0, up)
			want0 := localShadowExpected(cam, sh0, up, localShadowFloorMat, rig, render3d.LightVisibility{Directional0: 1, Point0: 1, SpotTiles: visAll0[:]})
			if diff := localShadowTestRGBDiff(px0, want0); diff > 10 {
				t.Errorf("tile 0 (%d,%d): gpu=%v cpu=%v (max diff %d, vis=%v)", x0, y0, px0, want0, diff, visAll0)
			}

			// Spot 1 has Strength=0, so its shadow point must be fully lit (vis == 1) and match CPU reference.
			ray1 := math3d.Vec3{X: pillarCenters[1].X - lights[1].Position.X, Z: pillarCenters[1].Z - lights[1].Position.Z}.Norm()
			sh1 := math3d.Vec3{X: pillarCenters[1].X + ray1.X*0.75, Y: 0, Z: pillarCenters[1].Z + ray1.Z*0.75}
			vis1 := render3d.EvaluateSpotShadowTile(u, atlasDepth, tileRes, 1, sh1, up)
			if vis1 != 1 {
				t.Errorf("tile 1 (Strength=0) vis = %v, want 1", vis1)
			}
			px1, x1, y1, ok1 := localShadowTestSamplePixel(sr.Image(), cam, sh1)
			if !ok1 {
				t.Fatalf("sh1 off-screen")
			}
			visAll1 := render3d.EvaluateSpotShadowAtlas(u, atlasDepth, tileRes, sh1, up)
			want1 := localShadowExpected(cam, sh1, up, localShadowFloorMat, rig, render3d.LightVisibility{Directional0: 1, Point0: 1, SpotTiles: visAll1[:]})
			if diff := localShadowTestRGBDiff(px1, want1); diff > 10 {
				t.Errorf("tile 1 (%d,%d): gpu=%v cpu=%v (max diff %d)", x1, y1, px1, want1, diff)
			}

			// NaN strength sanitization in CPU reference returns 1 (unshadowed).
			uBad := u
			uBad.Tiles[0].Strength = float32(math.NaN())
			if got := render3d.EvaluateSpotShadowTile(uBad, atlasDepth, tileRes, 0, sh0, up); got != 1 {
				t.Errorf("NaN strength vis = %v, want 1", got)
			}
		})
	}
}

// TestAreaShadowAtlasTilePenumbraWidensWithSize ray-casts a ledge 1 m above the floor into an area light tile's depth map and checks that the CPU reference's penumbra on the floor is centered on the ledge's shadow and as wide as a uniform rectangle's, size * 1 m / 3 m (issue #3761).
func TestAreaShadowAtlasTilePenumbraWidensWithSize(t *testing.T) {
	const tileRes = 256
	cfg := render3d.SpotShadowConfig{Resolution: tileRes, Near: 0.2, DepthBias: 0.0005, NormalBias: 0.01, Filter: render3d.LocalShadowFilterPCF3x3}
	widths := map[float32]float32{}
	for _, size := range []float32{0.4, 2.4} {
		light := render3d.AreaLight{Position: math3d.Vec3{Y: 4}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: size, Height: size, Color: math3d.Vec3One(), Intensity: 10, Range: 10}
		tile, err := render3d.NewAreaShadowAtlasTile(light, cfg, 0)
		if err != nil {
			t.Fatal(err)
		}
		if tile.AreaSize.X != tile.AreaSize.Y || !(tile.AreaSize.X > 0) || tile.NearFar != 0.2/10 {
			t.Fatalf("size %g: AreaSize %v, NearFar %g; want equal positive sides and near / range", size, tile.AreaSize, tile.NearFar)
		}
		inv, ok := tile.ViewProj.Inverse()
		if !ok {
			t.Fatal("area shadow view-projection is singular")
		}
		depth := make([]float32, 4*tileRes*tileRes)
		for i := range depth {
			depth[i] = 1
		}
		unproject := func(x, y, z float32) math3d.Vec3 {
			c := inv.MulVec4(math3d.Vec4{X: x, Y: y, Z: z, W: 1})
			return math3d.Vec3{X: c.X / c.W, Y: c.Y / c.W, Z: c.Z / c.W}
		}
		for py := range tileRes {
			for px := range tileRes {
				x, y := (float32(px)+0.5)/tileRes*2-1, 1-(float32(py)+0.5)/tileRes*2
				a, b := unproject(x, y, 0), unproject(x, y, 1)
				d := b.Sub(a)
				// The ledge covers y = 1 for x < 0; the floor is y = 0.
				hit := a.Add(d.Scale((0 - a.Y) / d.Y))
				if p := a.Add(d.Scale((1 - a.Y) / d.Y)); p.X < 0 {
					hit = p
				}
				c := tile.ViewProj.MulVec4(hit.Vec4(1))
				depth[(int(tile.UVRect.Y*2*tileRes)+py)*2*tileRes+int(tile.UVRect.X*2*tileRes)+px] = c.Z / c.W
			}
		}
		u := render3d.SpotShadowAtlasUniform{TileCount: 1}
		u.Tiles[0] = tile
		var lo, hi float32 = 9, -9
		for x := float32(-1.5); x <= 1.5; x += 0.01 {
			v := render3d.EvaluateSpotShadowTile(u, depth, tileRes, 0, math3d.Vec3{X: x}, math3d.Vec3Up())
			if v > 0.1 && v < 0.9 {
				lo, hi = min(lo, x), max(hi, x)
			}
		}
		if !(lo <= hi) {
			t.Fatalf("size %g: no penumbra on the floor", size)
		}
		if mid := (lo + hi) / 2; !(mid >= -0.15) || !(mid <= 0.15) {
			t.Errorf("size %g: penumbra spans [%.2f, %.2f], want it centered on x = 0", size, lo, hi)
		}
		// A uniform rectangle's penumbra is size / 3 wide with a linear ramp, so its 10-90% span is 0.8 of that.
		want := size * 0.8 / 3
		widths[size] = hi - lo
		t.Logf("size %g: 10-90%% penumbra [%.2f, %.2f], %.2f m wide, want %.2f m", size, lo, hi, hi-lo, want)
		if r := (hi - lo) / want; !(r >= 0.7) || !(r <= 1.3) {
			t.Errorf("size %g: penumbra %.2f m wide, want within 30%% of %.2f m", size, hi-lo, want)
		}
	}
	if !(widths[2.4] > 3*widths[0.4]) {
		t.Fatalf("penumbra widths %.2f m (size 0.4) and %.2f m (size 2.4): want the larger light's over three times as wide", widths[0.4], widths[2.4])
	}
}
