package lightbake

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeQuadMesh(halfW, halfH float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: 0, Z: -halfH},
			{X: -halfW, Y: 0, Z: halfH},
			{X: halfW, Y: 0, Z: halfH},
			{X: halfW, Y: 0, Z: -halfH},
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func makeBoxMesh(hx, hy, hz float32) render3d.Mesh {
	// Closed outward-facing CCW box mesh (6 faces, 24 vertices, 12 triangles).
	type face struct {
		n math3d.Vec3
		v [4]math3d.Vec3
	}
	faces := []face{
		{math3d.Vec3{X: 1}, [4]math3d.Vec3{{X: hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: hz}}},
		{math3d.Vec3{X: -1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: hz}, {X: -hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: -hz}}},
		{math3d.Vec3{Y: 1}, [4]math3d.Vec3{{X: -hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz}}},
		{math3d.Vec3{Y: -1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: hz}, {X: -hx, Y: -hy, Z: hz}}},
		{math3d.Vec3{Z: 1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: hz}}},
		{math3d.Vec3{Z: -1}, [4]math3d.Vec3{{X: hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: -hz}}},
	}
	m := render3d.Mesh{
		Positions: make([]math3d.Vec3, 0, 24),
		Normals:   make([]math3d.Vec3, 0, 24),
		UVs:       make([]math3d.Vec2, 0, 24),
		Indices:   make([]uint32, 0, 36),
	}
	for fi, f := range faces {
		base := uint32(fi * 4)
		for k := range 4 {
			m.Positions = append(m.Positions, f.v[k])
			m.Normals = append(m.Normals, f.n)
		}
		m.UVs = append(m.UVs, math3d.Vec2{X: 0, Y: 0}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 1, Y: 1}, math3d.Vec2{X: 0, Y: 1})
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	return m
}

func testRayQueryBakeScene() *Scene {
	floor := StaticMesh{
		Object:   "floor",
		Mesh:     makeQuadMesh(4, 4),
		World:    math3d.Mat4Identity(),
		Material: Material{BaseColor: math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75}, Roughness: 1},
	}
	// Red bounce wall on -X facing +X.
	wall := StaticMesh{
		Object:   "red_wall",
		Mesh:     makeQuadMesh(2, 4),
		World:    math3d.Translate(math3d.Vec3{X: -3.5, Y: 2, Z: 0}).Mul(math3d.RotateZ(-math.Pi / 2)),
		Material: Material{BaseColor: math3d.Vec3{X: 0.85, Y: 0.15, Z: 0.15}, Roughness: 1, DoubleSided: true},
	}
	// Shadow-casting pillar in the middle of the floor.
	pillar := StaticMesh{
		Object:   "pillar",
		Mesh:     makeBoxMesh(0.6, 1.0, 0.6),
		World:    math3d.Translate(math3d.Vec3{X: 0.5, Y: 1.0, Z: 0}),
		Material: Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}, Roughness: 1},
	}
	// Emissive ceiling panel.
	emissivePanel := StaticMesh{
		Object:   "emissive_panel",
		Mesh:     makeQuadMesh(0.8, 0.8),
		World:    math3d.Translate(math3d.Vec3{X: 1.5, Y: 3.2, Z: 0}).Mul(math3d.RotateX(math.Pi)),
		Material: Material{Emissive: math3d.Vec3{X: 2.0, Y: 2.2, Z: 2.5}, Roughness: 1},
	}
	return &Scene{
		Meshes: []StaticMesh{floor, wall, pillar, emissivePanel},
		Lights: []StaticLight{
			{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{X: -0.5, Y: -1.0, Z: -0.2}.Norm(),
				Color:     math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.85},
				Intensity: 3.0,
			},
			{
				Kind:      LightPoint,
				Position:  math3d.Vec3{X: -2.0, Y: 2.2, Z: 0.0},
				Color:     math3d.Vec3{X: 1.0, Y: 0.8, Z: 0.6},
				Intensity: 10.0,
				Range:     8.0,
			},
			{
				Kind:           LightSpot,
				Position:       math3d.Vec3{X: 2.2, Y: 2.8, Z: 1.5},
				Direction:      math3d.Vec3{X: -0.3, Y: -1.0, Z: -0.3}.Norm(),
				Color:          math3d.Vec3{X: 0.7, Y: 0.9, Z: 1.0},
				Intensity:      8.0,
				Range:          8.0,
				InnerConeAngle: math3d.DegToRad(15),
				OuterConeAngle: math3d.DegToRad(35),
			},
		},
		Sky: Sky{
			Enabled:  true,
			Gradient: true,
			Zenith:   math3d.Vec3{X: 0.25, Y: 0.4, Z: 0.7},
			Horizon:  math3d.Vec3{X: 0.5, Y: 0.55, Z: 0.6},
			Ground:   math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		},
	}
}

func TestRayQueryWGSLCompile(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"lightmap", rqLightmapWGSL},
		{"probe_sh", rqProbeSHWGSL},
		{"probe_validity", rqProbeValidityWGSL},
		{"camera_batch", rqCameraBatchWGSL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gpu.CompileWGSL(tc.src); err != nil {
				t.Fatalf("CompileWGSL(%s): %v", tc.name, err)
			}
		})
	}
}

func TestRayQueryBakeLightmapMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	if !sr.Device().SupportsRayQuery() || !sr.Device().SupportsCompute() {
		t.Fatal("software renderer is expected to support RayQuery and Compute")
	}

	scene := testRayQueryBakeScene()
	cpuOpts := Options{
		Resolution:    16,
		TexelsPerUnit: 2,
		Padding:       1,
		Samples:       16,
		Bounces:       2,
		Directional:   true,
		Denoise:       DenoiseNone,
		Dilation:      0,
		Seed:          42,
		Workers:       2,
	}
	cpuRes, err := Bake(scene, cpuOpts)
	if err != nil {
		t.Fatalf("CPU Bake: %v", err)
	}

	gpuOpts := cpuOpts
	gpuOpts.GPUDevice = sr.Device()
	gpuOpts.GPUWaiter = sr
	gpuRes, err := Bake(scene, gpuOpts)
	if err != nil {
		t.Fatalf("GPU RayQuery Bake: %v", err)
	}

	if len(cpuRes.Atlases) != len(gpuRes.Atlases) || len(cpuRes.Atlases) == 0 {
		t.Fatalf("atlas count mismatch: cpu=%d gpu=%d", len(cpuRes.Atlases), len(gpuRes.Atlases))
	}

	// Compare mean irradiance and per-texel agreement across covered texels (different RNG streams: Monte Carlo tolerance).
	var sumCPU, sumGPU math3d.Vec3
	var sumAbsDiff float64
	covered := 0
	for ai := range cpuRes.Atlases {
		ca := &cpuRes.Atlases[ai]
		ga := &gpuRes.Atlases[ai]
		for i, ok := range ca.Valid {
			if !ok {
				continue
			}
			if !ga.Valid[i] {
				t.Fatalf("atlas %d texel %d valid on CPU but not GPU", ai, i)
			}
			c, g := ca.Irradiance[i], ga.Irradiance[i]
			if !isFiniteVec3(g) {
				t.Fatalf("atlas %d texel %d GPU irradiance is non-finite: %v", ai, i, g)
			}
			sumCPU = sumCPU.Add(c)
			sumGPU = sumGPU.Add(g)
			sumAbsDiff += float64(c.Sub(g).Len())
			covered++
		}
	}
	if covered == 0 {
		t.Fatal("no covered texels baked")
	}
	meanCPU := sumCPU.Scale(1 / float32(covered))
	meanGPU := sumGPU.Scale(1 / float32(covered))
	relMeanErr := meanCPU.Sub(meanGPU).Len() / max(meanCPU.Len(), 1e-4)
	if relMeanErr > 0.08 {
		t.Fatalf("GPU RayQuery mean irradiance %v deviates from CPU %v by %.2f%% (want <= 8%%)", meanGPU, meanCPU, relMeanErr*100)
	}
	meanAbsDiff := sumAbsDiff / float64(covered)
	if meanAbsDiff > float64(meanCPU.Len())*0.18 {
		t.Fatalf("GPU RayQuery per-texel mean L2 diff %v too large relative to mean %v", meanAbsDiff, meanCPU.Len())
	}

	// Verify transparent fallback to CPU when device does not support RayQuery.
	noRT := gpu.NewSoftwareRendererWithFeatures(8, 8, gpu.FormatUndefined, gpu.Features{Compute: true, StorageBuffers: true})
	defer noRT.Close()
	if noRT.Device().SupportsRayQuery() {
		t.Fatal("expected noRT device to report SupportsRayQuery() == false")
	}
	fbOpts := cpuOpts
	fbOpts.GPUDevice = noRT.Device()
	fbOpts.GPUWaiter = noRT
	fbRes, err := Bake(scene, fbOpts)
	if err != nil {
		t.Fatalf("fallback Bake: %v", err)
	}
	for i := range cpuRes.Atlases[0].Irradiance {
		if cpuRes.Atlases[0].Irradiance[i] != fbRes.Atlases[0].Irradiance[i] {
			t.Fatalf("non-RayQuery fallback differed from CPU at texel %d: %v vs %v", i, fbRes.Atlases[0].Irradiance[i], cpuRes.Atlases[0].Irradiance[i])
		}
	}

	// Verify edge cases: empty scene and single-triangle mesh on GPU RayQuery.
	if emptyRes, err := Bake(&Scene{}, gpuOpts); err != nil || len(emptyRes.Atlases) != 0 {
		t.Fatalf("empty scene GPU Bake: res=%v err=%v", emptyRes, err)
	}
	singleTri := &Scene{
		Meshes: []StaticMesh{{
			Object: "single_tri",
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 2}, {X: 2, Y: 0, Z: 0}},
				Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}},
			},
			Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1},
		}},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 2}},
	}
	if triRes, err := Bake(singleTri, gpuOpts); err != nil || triRes.Stats.CoveredTexels == 0 {
		t.Fatalf("single-triangle GPU Bake failed: stats=%+v err=%v", triRes.Stats, err)
	}

	// Verify AlphaMask cutout blocker works on GPU RayQuery.
	maskTex := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	// Left column transparent (A=0), right column opaque (A=255).
	maskTex.SetNRGBA(0, 0, color.NRGBA{A: 0})
	maskTex.SetNRGBA(0, 1, color.NRGBA{A: 0})
	maskTex.SetNRGBA(1, 0, color.NRGBA{A: 255})
	maskTex.SetNRGBA(1, 1, color.NRGBA{A: 255})
	alphaScene := &Scene{
		Meshes: []StaticMesh{
			{Object: "receiver", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
			{
				Object: "cutout",
				Mesh:   makeQuadMesh(2.5, 2.5),
				World:  math3d.Translate(math3d.Vec3{Y: 1}),
				Material: Material{
					DoubleSided:      true,
					AlphaMode:        render3d.AlphaMask,
					Alpha:            1,
					AlphaCutoff:      0.5,
					BaseColorTexture: maskTex,
					Samplers: TextureSamplers{BaseColor: &render3d.SamplerOptions{
						MagFilter: gpu.FilterNearest,
						AddressU:  gpu.AddressClampToEdge,
						AddressV:  gpu.AddressClampToEdge,
					}},
				},
			},
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}},
	}
	alphaOpts := gpuOpts
	alphaOpts.DirectOnly = true
	alphaOpts.Samples = 4
	alphaGPU, err := Bake(alphaScene, alphaOpts)
	if err != nil {
		t.Fatalf("AlphaMask GPU Bake: %v", err)
	}
	alphaCPUOpts := alphaOpts
	alphaCPUOpts.GPUDevice = nil
	alphaCPU, err := Bake(alphaScene, alphaCPUOpts)
	if err != nil {
		t.Fatalf("AlphaMask CPU Bake: %v", err)
	}
	recAtlas := alphaGPU.Objects[0].AtlasIndex
	var litGPU, darkGPU int
	for i, ok := range alphaGPU.Atlases[recAtlas].Valid {
		if !ok {
			continue
		}
		if alphaGPU.Atlases[recAtlas].Irradiance[i].X > 0.5 {
			litGPU++
		} else {
			darkGPU++
		}
	}
	if litGPU == 0 || darkGPU == 0 {
		t.Fatalf("AlphaMask GPU Bake did not split lit/shadowed texels on receiver atlas %d: lit=%d dark=%d", recAtlas, litGPU, darkGPU)
	}
	var sumA, sumB float64
	for ai := range alphaCPU.Atlases {
		for i, ok := range alphaCPU.Atlases[ai].Valid {
			if !ok {
				continue
			}
			sumA += float64(alphaCPU.Atlases[ai].Irradiance[i].X)
			sumB += float64(alphaGPU.Atlases[ai].Irradiance[i].X)
		}
	}
	if math.Abs(sumA-sumB) > 0.05*max(sumA, 1) {
		t.Fatalf("AlphaMask GPU sum %v vs CPU sum %v", sumB, sumA)
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestRayQueryBakeLightProbeGridMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	scene := testRayQueryBakeScene()
	bvh, _, err := buildSceneBVH(scene)
	if err != nil {
		t.Fatal(err)
	}
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: -2.5, Y: 0.5, Z: -2.5},
		Max: math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5},
	}
	counts := [3]int{3, 2, 3}
	cpuOpts := Options{
		ProbeSamples: 64,
		Bounces:      2,
		Seed:         17,
		Workers:      2,
	}
	cpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, counts, cpuOpts)
	if err != nil {
		t.Fatalf("CPU BakeLightProbeGrid: %v", err)
	}

	gpuOpts := cpuOpts
	gpuOpts.GPUDevice = sr.Device()
	gpuOpts.GPUWaiter = sr
	gpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, counts, gpuOpts)
	if err != nil {
		t.Fatalf("GPU RayQuery BakeLightProbeGrid: %v", err)
	}

	dirs := []math3d.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}
	var totalCPU, totalDiff float64
	for i := range cpuGrid.Probes {
		for _, d := range dirs {
			c := cpuGrid.Probes[i].Evaluate(d)
			g := gpuGrid.Probes[i].Evaluate(d)
			for ch := range 3 {
				if math.IsNaN(float64(g[ch])) || math.IsInf(float64(g[ch]), 0) {
					t.Fatalf("probe %d dir %v non-finite GPU irradiance %v", i, d, g)
				}
				totalCPU += math.Abs(float64(c[ch]))
				totalDiff += math.Abs(float64(c[ch] - g[ch]))
			}
		}
	}
	if totalCPU <= 0 || totalDiff > 0.12*totalCPU {
		t.Fatalf("GPU RayQuery probe grid differed too much from CPU: diff=%v over total=%v (%.2f%%)", totalDiff, totalCPU, 100*totalDiff/max(totalCPU, 1e-6))
	}

	// Verify transparent fallback when SupportsRayQuery() is false.
	noRT := gpu.NewSoftwareRendererWithFeatures(8, 8, gpu.FormatUndefined, gpu.Features{Compute: true, StorageBuffers: true})
	defer noRT.Close()
	fbOpts := cpuOpts
	fbOpts.GPUDevice = noRT.Device()
	fbOpts.GPUWaiter = noRT
	fbGrid, err := BakeLightProbeGrid(bvh, scene, bounds, counts, fbOpts)
	if err != nil {
		t.Fatalf("fallback BakeLightProbeGrid: %v", err)
	}
	for i := range cpuGrid.Probes {
		if cpuGrid.Probes[i] != fbGrid.Probes[i] {
			t.Fatalf("non-RayQuery fallback differed from CPU at probe %d", i)
		}
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestRayQueryRenderCameraMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	scene := cornerScene()
	cpuOpts := CameraRenderOptions{
		Width:   24,
		Height:  16,
		Samples: 4,
		Bounces: 2,
		Seed:    9,
		Workers: 2,
	}
	cpuImg, err := renderSceneCamera(scene, frontCamera(), cpuOpts)
	if err != nil {
		t.Fatalf("CPU renderSceneCamera: %v", err)
	}

	gpuOpts := cpuOpts
	gpuOpts.GPUDevice = sr.Device()
	gpuOpts.GPUWaiter = sr
	gpuImg, err := renderSceneCamera(scene, frontCamera(), gpuOpts)
	if err != nil {
		t.Fatalf("GPU RayQuery renderSceneCamera: %v", err)
	}
	if gpuImg.HardwareReadbacks == 0 {
		t.Fatal("expected HardwareReadbacks > 0 for RayQuery RenderCamera")
	}

	var total, delta float32
	for i, c := range cpuImg.Pix {
		g := gpuImg.Pix[i]
		if !isFiniteVec3(g) {
			t.Fatalf("pixel %d non-finite GPU radiance %v", i, g)
		}
		total += c.Len()
		delta += c.Sub(g).Len()
	}
	if !(total > 0 && delta < 0.01*total) {
		t.Fatalf("RayQuery RenderCamera radiance diff %v over %v (want < 1%%)", delta, total)
	}

	// Verify transparent fallback to CPU when SupportsRayQuery() is false.
	noRT := gpu.NewSoftwareRendererWithFeatures(8, 8, gpu.FormatUndefined, gpu.Features{Compute: true, StorageBuffers: true})
	defer noRT.Close()
	fbOpts := cpuOpts
	fbOpts.GPUDevice = noRT.Device()
	fbOpts.GPUWaiter = noRT
	fbImg, err := renderSceneCamera(scene, frontCamera(), fbOpts)
	if err != nil {
		t.Fatalf("fallback renderSceneCamera: %v", err)
	}
	for i := range cpuImg.Pix {
		if cpuImg.Pix[i] != fbImg.Pix[i] {
			t.Fatalf("non-RayQuery fallback differed from CPU at pixel %d: %v vs %v", i, fbImg.Pix[i], cpuImg.Pix[i])
		}
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}
