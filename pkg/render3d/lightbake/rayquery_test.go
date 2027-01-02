package lightbake

import (
	"image"
	"image/color"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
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
		{"camera_full_plain", rqCameraFeatures{}.wgsl()},
		{"camera_full_everything", rqCameraFeatures{pickLight: true, layered: true, normalMaps: true, triplanar: true, glass: true, alphaTest: true, shadowView: true, lens: true, adaptive: true}.wgsl()},
		{"camera_full_planned", rqCameraFeatures{planned: true}.wgsl()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gpu.CompileWGSL(tc.src); err != nil {
				t.Fatalf("CompileWGSL(%s): %v", tc.name, err)
			}
		})
	}
}

// TestRayQueryCameraShaderHasOneCopy counts how often the camera shader's largest functions are in it once every call is inlined, as AMD's driver does before it optimizes: a second copy of the lobes or a few more ray queries cost it seconds, and when the registers run out it compiles everything again.
func TestRayQueryCameraShaderHasOneCopy(t *testing.T) {
	src := regexp.MustCompile(`//.*`).ReplaceAllString(rqCameraFeatures{}.wgsl(), "")
	bodies := map[string]string{}
	for _, f := range strings.Split(src, "\nfn ")[1:] {
		name, body, _ := strings.Cut(f, "(")
		bodies[name], _, _ = strings.Cut(body, "\n}")
	}
	call := regexp.MustCompile(`\b(\w+)\(`)
	copies := map[string]int{}
	var inline func(name string)
	inline = func(name string) {
		copies[name]++
		for _, c := range call.FindAllStringSubmatch(bodies[name], -1) {
			if _, ok := bodies[c[1]]; ok || c[1] == "rayQueryInitialize" {
				inline(c[1])
			}
		}
	}
	inline("render_camera_full")
	for name, most := range map[string]int{
		"cam_eval_cos": 1, "cam_pdf": 1, "cam_scatter": 1, "cam_shade": 1, "cam_read_maps": 1, "cam_emissive_toward": 1,
		"rayQueryInitialize": 4, // the fourth only runs for lights with a shadow mask
	} {
		if n := copies[name]; n == 0 || n > most {
			t.Errorf("%s is in the shader %d times, want 1 to %d", name, n, most)
		}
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
	if !(relMeanErr <= 0.08) {
		t.Fatalf("GPU RayQuery mean irradiance %v deviates from CPU %v by %.2f%% (want <= 8%%)", meanGPU, meanCPU, relMeanErr*100)
	}
	meanAbsDiff := sumAbsDiff / float64(covered)
	if !(meanAbsDiff <= float64(meanCPU.Len())*0.18) {
		t.Fatalf("GPU RayQuery per-texel mean L2 diff %v too large relative to mean %v", meanAbsDiff, meanCPU.Len())
	}

	// Verify transparent fallback to CPU when device does not support RayQuery.
	noRT := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: &gpu.Features{Compute: true, StorageBuffers: true}})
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
	if !(math.Abs(sumA-sumB) <= 0.05*max(sumA, 1)) {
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
	if !(totalCPU > 0) || !(totalDiff <= 0.12*totalCPU) {
		t.Fatalf("GPU RayQuery probe grid differed too much from CPU: diff=%v over total=%v (%.2f%%)", totalDiff, totalCPU, 100*totalDiff/max(totalCPU, 1e-6))
	}

	// Verify transparent fallback when SupportsRayQuery() is false.
	noRT := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: &gpu.Features{Compute: true, StorageBuffers: true}})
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
		Passes:  PassDepth, // Recording a pass keeps the shading, and so the CPU's samples, on the CPU.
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
	noRT := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: &gpu.Features{Compute: true, StorageBuffers: true}})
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

func meanAtlasRGB(a AtlasData) math3d.Vec3 {
	var sum math3d.Vec3
	var n int
	for i, ok := range a.Valid {
		if ok {
			sum = sum.Add(a.Irradiance[i])
			n++
		}
	}
	if n == 0 {
		return math3d.Vec3{}
	}
	return sum.Scale(1 / float32(n))
}

func TestRayQueryAlphaMaskEdgeCasesAndCameraModes(t *testing.T) {
	beforeRes := render3d.ResourceSummary()
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	// 1. Alpha == 0 with AlphaCutoff == 0.5 must be fully cut out (transparent, no shadow),
	// matching CPU camera_maps.go (no Alpha==0 -> 1 override).
	t.Run("alpha_zero_transparent", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object:   "floor",
					Mesh:     makeQuadMesh(3, 3),
					World:    math3d.Mat4Identity(),
					Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1},
				},
				{
					Object: "cutout_blocker",
					Mesh:   makeQuadMesh(3, 3),
					World:  math3d.Translate(math3d.Vec3{Y: 1.5}),
					Material: Material{
						BaseColor:   math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
						AlphaMode:   render3d.AlphaMask,
						Alpha:       0,
						AlphaCutoff: 0.5,
						DoubleSided: true,
					},
				},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 4,
			}},
		}
		cpuOpts := Options{Resolution: 16, Samples: 8, Bounces: 1, Seed: 3, Workers: 2, Denoise: DenoiseNone}
		gpuOpts := cpuOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr

		cpuRes, err := Bake(scene, cpuOpts)
		if err != nil {
			t.Fatal(err)
		}
		gpuRes, err := Bake(scene, gpuOpts)
		if err != nil {
			t.Fatal(err)
		}
		cpuMean := meanAtlasRGB(cpuRes.Atlases[0])
		gpuMean := meanAtlasRGB(gpuRes.Atlases[0])
		if !(gpuMean.X >= 0.8) || !(math.Abs(float64(cpuMean.X-gpuMean.X)) <= 0.1) {
			t.Fatalf("Alpha=0 AlphaMask should pass light: cpu=%v gpu=%v", cpuMean, gpuMean)
		}
	})

	// 2. AlphaCutoff == 0 must be completely opaque (no AlphaCutoff==0 -> 0.5 override), even with low-alpha texture.
	t.Run("cutoff_zero_opaque", func(t *testing.T) {
		lowAlpha := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for y := range 2 {
			for x := range 2 {
				lowAlpha.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 10})
			}
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object:   "floor",
					Mesh:     makeQuadMesh(2, 2),
					World:    math3d.Mat4Identity(),
					Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1},
				},
				{
					Object: "opaque_mask",
					Mesh:   makeQuadMesh(3, 3),
					World:  math3d.Translate(math3d.Vec3{Y: 1.5}),
					Material: Material{
						BaseColor:        math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
						BaseColorTexture: lowAlpha,
						AlphaMode:        render3d.AlphaMask,
						Alpha:            1,
						AlphaCutoff:      0,
						DoubleSided:      true,
					},
				},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 4,
			}},
		}
		cpuOpts := Options{Resolution: 16, Samples: 8, Bounces: 1, Seed: 4, Workers: 2, Denoise: DenoiseNone}
		gpuOpts := cpuOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr

		cpuRes, err := Bake(scene, cpuOpts)
		if err != nil {
			t.Fatal(err)
		}
		gpuRes, err := Bake(scene, gpuOpts)
		if err != nil {
			t.Fatal(err)
		}
		// Compare the shadow-receiving floor probe directly below the blocker.
		cpuGrid, err := BakeLightProbeGrid(cpuRes.BVH, scene, math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: 0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}, [3]int{1, 1, 1}, Options{ProbeSamples: 16, Bounces: 1, Seed: 4, Workers: 1})
		if err != nil {
			t.Fatal(err)
		}
		gpuGrid, err := BakeLightProbeGrid(gpuRes.BVH, scene, math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: 0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}, [3]int{1, 1, 1}, Options{ProbeSamples: 16, Bounces: 1, Seed: 4, Workers: 1, GPUDevice: sr.Device(), GPUWaiter: sr})
		if err != nil {
			t.Fatal(err)
		}
		cIrr := cpuGrid.Probes[0].Evaluate(math3d.Vec3{Y: 1})
		gIrr := gpuGrid.Probes[0].Evaluate(math3d.Vec3{Y: 1})
		if !(gIrr[0] <= 0.05) || !(math.Abs(float64(cIrr[0]-gIrr[0])) <= 0.05) {
			t.Fatalf("AlphaCutoff=0 should stay fully opaque and block light: cpu=%v gpu=%v", cIrr, gIrr)
		}
	})

	// 3. Default bilinear AlphaMask sampler (Samplers.BaseColor == nil) + constant non-white RGB tint.
	t.Run("bilinear_and_constant_rgb_tint", func(t *testing.T) {
		tex := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		tex.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		tex.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 0})

		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object: "red_mask_wall",
					Mesh:   makeQuadMesh(2, 2),
					World:  math3d.Mat4Identity(),
					Material: Material{
						BaseColor:        math3d.Vec3One(),
						BaseColorTexture: tex,
						AlphaMode:        render3d.AlphaMask,
						Alpha:            1,
						AlphaCutoff:      0.6,
						DoubleSided:      true,
					},
				},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 6,
			}},
		}
		bvh, _, err := buildSceneBVH(scene)
		if err != nil {
			t.Fatal(err)
		}
		bounds := math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: 0.6, Z: 0}, Max: math3d.Vec3{X: 1.5, Y: 0.6, Z: 0}}
		cpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, [3]int{3, 1, 1}, Options{ProbeSamples: 64, Bounces: 2, Seed: 7, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		gpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, [3]int{3, 1, 1}, Options{ProbeSamples: 64, Bounces: 2, Seed: 7, Workers: 2, GPUDevice: sr.Device(), GPUWaiter: sr})
		if err != nil {
			t.Fatal(err)
		}
		cDown := cpuGrid.Probes[0].Evaluate(math3d.Vec3{Y: -1})
		gDown := gpuGrid.Probes[0].Evaluate(math3d.Vec3{Y: -1})
		if !(gDown[0] >= 0.2) || !(gDown[1] <= gDown[0]*0.25) {
			t.Fatalf("expected red diffuse bounce from constant-red AlphaMask texture: cpu=%v gpu=%v", cDown, gDown)
		}
		if !(math.Abs(float64(cDown[0]-gDown[0])) <= 0.25*max(float64(cDown[0]), 0.1)) {
			t.Fatalf("GPU bilinear constant-RGB AlphaMask bounce diverged from CPU: cpu=%v gpu=%v", cDown, gDown)
		}
	})

	// 4. RenderCamera with an all-cutout scene must succeed and return sky-only image matching CPU.
	t.Run("camera_all_cutout_sky_only", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "all_cut",
				Mesh:   makeQuadMesh(4, 4),
				World:  math3d.Translate(math3d.Vec3{Y: 1}),
				Material: Material{
					BaseColor:   math3d.Vec3One(),
					AlphaMode:   render3d.AlphaMask,
					Alpha:       0,
					AlphaCutoff: 0.5,
					DoubleSided: true,
				},
			}},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.2, Y: 0.5, Z: 0.9}, Intensity: 1},
		}
		camOpts := CameraRenderOptions{Width: 8, Height: 6, Samples: 2, Bounces: 1, Seed: 5, Workers: 2}
		cpuImg, err := renderSceneCamera(scene, frontCamera(), camOpts)
		if err != nil {
			t.Fatalf("CPU all-cutout camera: %v", err)
		}
		gpuOpts := camOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuImg, err := renderSceneCamera(scene, frontCamera(), gpuOpts)
		if err != nil {
			t.Fatalf("GPU RayQuery all-cutout camera: %v", err)
		}
		for i := range cpuImg.Pix {
			if !(cpuImg.Pix[i].Sub(gpuImg.Pix[i]).Len() <= 1e-4) {
				t.Fatalf("all-cutout pixel %d mismatch: cpu=%v gpu=%v", i, cpuImg.Pix[i], gpuImg.Pix[i])
			}
		}
	})

	// 5. RenderCamera with VertexColors and Triplanar AlphaMask must resolve accurately via host retry.
	t.Run("camera_triplanar_and_vertex_colors_alphamask", func(t *testing.T) {
		tex := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		tex.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		tex.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
		tex.SetNRGBA(0, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
		tex.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

		vcQuad := makeQuadMesh(1.5, 1.5)
		vcQuad.LinearColors = []math3d.Vec4{
			{X: 1, Y: 0.4, Z: 0.2, W: 1.0},
			{X: 1, Y: 0.4, Z: 0.2, W: 0.0},
			{X: 1, Y: 0.4, Z: 0.2, W: 0.0},
			{X: 1, Y: 0.4, Z: 0.2, W: 1.0},
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object: "vc_mask",
					Mesh:   vcQuad,
					World:  math3d.Translate(math3d.Vec3{X: -0.6, Y: 1.0, Z: 0}).Mul(math3d.RotateX(math.Pi / 2)),
					Material: Material{
						BaseColor:    math3d.Vec3One(),
						AlphaMode:    render3d.AlphaMask,
						Alpha:        1,
						AlphaCutoff:  0.5,
						VertexColors: true,
						DoubleSided:  true,
					},
				},
				{
					Object: "triplanar_mask",
					Mesh:   makeQuadMesh(1.5, 1.5),
					World:  math3d.Translate(math3d.Vec3{X: 0.6, Y: 1.0, Z: 0.2}).Mul(math3d.RotateX(math.Pi / 2)),
					Material: Material{
						BaseColor:        math3d.Vec3{X: 0.2, Y: 0.8, Z: 0.3},
						BaseColorTexture: tex,
						AlphaMode:        render3d.AlphaMask,
						Alpha:            1,
						AlphaCutoff:      0.5,
						Triplanar:        true,
						DoubleSided:      true,
					},
				},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{X: 0, Y: -0.6, Z: -0.8},
				Color:     math3d.Vec3One(),
				Intensity: 3,
			}},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.4}, Intensity: 1},
		}
		camOpts := CameraRenderOptions{Width: 16, Height: 12, Samples: 16, Bounces: 1, Seed: 13, Workers: 2}
		cpuImg, err := renderSceneCamera(scene, frontCamera(), camOpts)
		if err != nil {
			t.Fatal(err)
		}
		gpuOpts := camOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuImg, err := renderSceneCamera(scene, frontCamera(), gpuOpts)
		if err != nil {
			t.Fatal(err)
		}
		var sumCPU, sumGPU math3d.Vec3
		for i := range cpuImg.Pix {
			sumCPU = sumCPU.Add(cpuImg.Pix[i])
			sumGPU = sumGPU.Add(gpuImg.Pix[i])
		}
		meanCPU := sumCPU.Scale(1 / float32(len(cpuImg.Pix)))
		meanGPU := sumGPU.Scale(1 / float32(len(gpuImg.Pix)))
		relErr := meanCPU.Sub(meanGPU).Len() / max(meanCPU.Len(), 1e-4)
		if !(meanCPU.Len() > 0 && relErr < 0.03) {
			t.Fatalf("VertexColors/Triplanar AlphaMask camera mean mismatch: cpu=%v gpu=%v relErr=%.2f%%", meanCPU, meanGPU, relErr*100)
		}
	})

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestRayQueryDegenerateLightsSanitized(t *testing.T) {
	beforeRes := render3d.ResourceSummary()
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	nan := float32(math.NaN())
	scene := &Scene{
		Meshes: []StaticMesh{{
			Object:   "floor",
			Mesh:     makeQuadMesh(2, 2),
			World:    math3d.Mat4Identity(),
			Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1},
		}},
		Lights: []StaticLight{
			// Zero-direction directional light must NOT fabricate Vec3{Y:-1}.
			{Kind: LightDirectional, Direction: math3d.Vec3{}, Color: math3d.Vec3One(), Intensity: 10},
			// Zero-direction spot light must emit nothing.
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{}, OuterConeAngle: 0.5, Color: math3d.Vec3One(), Intensity: 10},
			// NaN position point light must emit nothing and produce no NaN.
			{Kind: LightPoint, Position: math3d.Vec3{X: nan, Y: 2, Z: 0}, Color: math3d.Vec3One(), Intensity: 10},
			// NaN width area light must emit nothing and produce no NaN.
			{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Width: nan, Height: 1, Color: math3d.Vec3One(), Intensity: 10},
		},
		Sky: Sky{Enabled: false},
	}

	cpuOpts := Options{Resolution: 16, Samples: 8, Bounces: 1, Seed: 1, Workers: 2, Denoise: DenoiseNone}
	gpuOpts := cpuOpts
	gpuOpts.GPUDevice = sr.Device()
	gpuOpts.GPUWaiter = sr

	cpuRes, err := Bake(scene, cpuOpts)
	if err != nil {
		t.Fatal(err)
	}
	gpuRes, err := Bake(scene, gpuOpts)
	if err != nil {
		t.Fatal(err)
	}
	for i, px := range gpuRes.Atlases[0].Irradiance {
		if !isFiniteVec3(px) || !(px.Len() <= 1e-5) {
			t.Fatalf("GPU texel %d expected zero light from degenerate lights, got %v (cpu=%v)", i, px, cpuRes.Atlases[0].Irradiance[i])
		}
	}

	bvh, _, err := buildSceneBVH(scene)
	if err != nil {
		t.Fatal(err)
	}
	gpuGrid, err := BakeLightProbeGrid(bvh, scene, math3d.AABB{Min: math3d.Vec3{Y: 1}, Max: math3d.Vec3{Y: 1}}, [3]int{1, 1, 1}, Options{
		ProbeSamples: 16, Bounces: 1, Seed: 1, Workers: 1, GPUDevice: sr.Device(), GPUWaiter: sr,
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, c := range gpuGrid.Probes[0].Coeff {
		for ch := range 3 {
			if math.IsNaN(float64(c[ch])) || math.IsInf(float64(c[ch]), 0) || !(math.Abs(float64(c[ch])) <= 1e-5) {
				t.Fatalf("GPU probe SH[%d][%d] expected 0 for degenerate lights, got %v", k, ch, c[ch])
			}
		}
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func makeCheckerNRGBA(w, h int, a, b color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if (x+y)%2 == 0 {
				img.SetNRGBA(x, y, a)
			} else {
				img.SetNRGBA(x, y, b)
			}
		}
	}
	return img
}

func makeQuadCookieNRGBA() *image.NRGBA {
	// 4x4 asymmetric projector cookie:
	// top-left bright warm gold, bottom-right bright cyan, other quadrants dark.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			switch {
			case x < 2 && y < 2:
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 180, B: 40, A: 255})
			case x >= 2 && y >= 2:
				img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 210, B: 255, A: 255})
			default:
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}
	return img
}

func buildTestRayTracerForScene(t *testing.T, scene *Scene) *rayTracer {
	t.Helper()
	bvh, mats, err := buildSceneBVH(scene)
	if err != nil {
		t.Fatalf("buildSceneBVH: %v", err)
	}
	return &rayTracer{
		bvh:         bvh,
		tris:        bvh.tris,
		materials:   mats,
		maps:        bvh.maps,
		triData:     bvh.triData,
		lights:      scene.Lights,
		spotCookies: buildSpotCookies(scene.Lights),
	}
}

func TestCanUseFullRayQueryBakeFeatures(t *testing.T) {
	tex := makeCheckerNRGBA(4, 4, color.NRGBA{R: 230, G: 80, B: 40, A: 255}, color.NRGBA{R: 40, G: 180, B: 220, A: 255})
	vcQuad := makeQuadMesh(2, 2)
	vcQuad.LinearColors = []math3d.Vec4{
		{X: 1, Y: 0.2, Z: 0.2, W: 1},
		{X: 0.2, Y: 1, Z: 0.2, W: 1},
		{X: 0.2, Y: 0.2, Z: 1, W: 1},
		{X: 1, Y: 1, Z: 0.2, W: 1},
	}

	supported := []struct {
		name  string
		scene *Scene
	}{
		{
			name: "albedo_texture",
			scene: &Scene{Meshes: []StaticMesh{{
				Object: "floor", Mesh: makeQuadMesh(2, 2),
				Material: Material{
					BaseColor:        math3d.Vec3One(),
					BaseColorTexture: tex,
					UVTransform:      render3d.UVTransform{Scale: [2]float32{2, 2}, Offset: [2]float32{0.25, 0.5}},
					Samplers: TextureSamplers{BaseColor: &render3d.SamplerOptions{
						AddressU: gpu.AddressMirrorRepeat, AddressV: gpu.AddressClampToEdge,
					}},
				},
			}}},
		},
		{
			name: "emissive_texture",
			scene: &Scene{Meshes: []StaticMesh{{
				Object: "panel", Mesh: makeQuadMesh(2, 2),
				Material: Material{
					Emissive:        math3d.Vec3{X: 4, Y: 4, Z: 4},
					EmissiveTexture: tex,
					UVTransform:     render3d.UVTransform{Scale: [2]float32{1.5, 1.5}, Offset: [2]float32{0.1, 0.2}},
					Samplers: TextureSamplers{Emissive: &render3d.SamplerOptions{
						MagFilter: gpu.FilterNearest, AddressU: gpu.AddressRepeat, AddressV: gpu.AddressRepeat,
					}},
				},
			}}},
		},
		{
			name: "vertex_colors",
			scene: &Scene{Meshes: []StaticMesh{{
				Object: "vc", Mesh: vcQuad,
				Material: Material{BaseColor: math3d.Vec3One(), VertexColors: true},
			}}},
		},
		{
			name: "triplanar",
			scene: &Scene{Meshes: []StaticMesh{{
				Object: "tri", Mesh: makeBoxMesh(1, 1, 1),
				Material: Material{
					BaseColor:        math3d.Vec3One(),
					BaseColorTexture: tex,
					Emissive:         math3d.Vec3{X: 1, Y: 1, Z: 1},
					EmissiveTexture:  tex,
					Triplanar:        true,
					UVTransform:      render3d.UVTransform{Scale: [2]float32{0.5, 0.5}},
				},
			}}},
		},
		{
			name: "spot_cookie",
			scene: &Scene{
				Meshes: []StaticMesh{{Object: "floor", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One()}}},
				Lights: []StaticLight{{
					Kind:           LightSpot,
					Position:       math3d.Vec3{Y: 3},
					Direction:      math3d.Vec3{Y: -1},
					Color:          math3d.Vec3One(),
					Intensity:      10,
					OuterConeAngle: math3d.DegToRad(40),
					Projector:      makeQuadCookieNRGBA(),
				}},
			},
		},
		{
			name: "point_radius",
			scene: &Scene{
				Meshes: []StaticMesh{{Object: "floor", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One()}}},
				Lights: []StaticLight{{
					Kind: LightPoint, Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3One(), Intensity: 5, Radius: 0.3,
				}},
			},
		},
		{
			name: "area_spread",
			scene: &Scene{
				Meshes: []StaticMesh{{Object: "floor", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One()}}},
				Lights: []StaticLight{{
					Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1},
					Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 5, Spread: math3d.DegToRad(30),
				}},
			},
		},
	}
	for _, tc := range supported {
		t.Run("supported/"+tc.name, func(t *testing.T) {
			rt := buildTestRayTracerForScene(t, tc.scene)
			if !rt.canUseFullRayQueryBake() {
				t.Fatalf("expected canUseFullRayQueryBake() == true for %s, got fallback reason %q", tc.name, rt.rayQueryFallbackReason())
			}
		})
	}

	// Unsupported features must still fall back to CPU with a descriptive reason.
	pointStrip := image.NewNRGBA(image.Rect(0, 0, 24, 4))
	unsupported := []struct {
		name  string
		scene *Scene
	}{
		{
			name: "alpha_blend",
			scene: &Scene{Meshes: []StaticMesh{{
				Object: "glass", Mesh: makeQuadMesh(2, 2),
				Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaBlend, Alpha: 0.5},
			}}},
		},
		{
			name: "point_cookie",
			scene: &Scene{
				Meshes: []StaticMesh{{Object: "floor", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One()}}},
				Lights: []StaticLight{{
					Kind: LightPoint, Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3One(), Intensity: 5, Projector: pointStrip,
				}},
			},
		},
	}
	for _, tc := range unsupported {
		t.Run("fallback/"+tc.name, func(t *testing.T) {
			rt := buildTestRayTracerForScene(t, tc.scene)
			if rt.canUseFullRayQueryBake() {
				t.Fatalf("expected canUseFullRayQueryBake() == false for %s", tc.name)
			}
			if rt.rayQueryFallbackReason() == "" {
				t.Fatalf("expected non-empty rayQueryFallbackReason() for %s", tc.name)
			}
		})
	}
}

func TestRayQueryBakeTexturedVertexColorTriplanarSpotCookieMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	if !sr.Device().SupportsRayQuery() || !sr.Device().SupportsCompute() {
		t.Fatal("software renderer is expected to support RayQuery and Compute")
	}

	compareLightmap := func(t *testing.T, scene *Scene, cpuOpts Options, maxRelMean, maxRelL2 float64) {
		t.Helper()
		cpuRes, err := Bake(scene, cpuOpts)
		if err != nil {
			t.Fatalf("CPU Bake: %v", err)
		}
		if cpuRes.Stats.Device != "cpu" {
			t.Fatalf("CPU Bake reported Device=%q, want cpu", cpuRes.Stats.Device)
		}
		gpuOpts := cpuOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuRes, err := Bake(scene, gpuOpts)
		if err != nil {
			t.Fatalf("GPU RayQuery Bake: %v", err)
		}
		if gpuRes.Stats.Device != "gpu-rayquery" || gpuRes.Stats.FallbackReason != "" {
			t.Fatalf("expected GPU RayQuery bake, got Device=%q FallbackReason=%q", gpuRes.Stats.Device, gpuRes.Stats.FallbackReason)
		}
		if len(cpuRes.Atlases) != len(gpuRes.Atlases) || len(cpuRes.Atlases) == 0 {
			t.Fatalf("atlas count mismatch: cpu=%d gpu=%d", len(cpuRes.Atlases), len(gpuRes.Atlases))
		}
		var sumCPU, sumGPU math3d.Vec3
		var sumAbsDiff float64
		covered := 0
		for ai := range cpuRes.Atlases {
			ca, ga := &cpuRes.Atlases[ai], &gpuRes.Atlases[ai]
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
		relMeanErr := float64(meanCPU.Sub(meanGPU).Len()) / float64(max(meanCPU.Len(), 1e-4))
		if !(relMeanErr <= maxRelMean) {
			t.Fatalf("GPU mean irradiance %v deviates from CPU %v by %.2f%% (want <= %.1f%%)", meanGPU, meanCPU, relMeanErr*100, maxRelMean*100)
		}
		meanAbsDiff := sumAbsDiff / float64(covered)
		if !(meanAbsDiff <= float64(max(meanCPU.Len(), 1e-4))*maxRelL2) {
			t.Fatalf("GPU per-texel mean L2 diff %v too large relative to mean %v (ratio %.2f%% > %.1f%%)",
				meanAbsDiff, meanCPU.Len(), 100*meanAbsDiff/float64(max(meanCPU.Len(), 1e-4)), maxRelL2*100)
		}
	}

	// 1. Direct-only spot cookie projection: deterministic (zero MC noise), verify tight agreement.
	t.Run("spot_cookie_direct", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object:   "floor",
				Mesh:     makeQuadMesh(3, 3),
				World:    math3d.Mat4Identity(),
				Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1},
			}},
			Lights: []StaticLight{{
				Kind:           LightSpot,
				Position:       math3d.Vec3{X: 0, Y: 3.0, Z: 0},
				Direction:      math3d.Vec3{X: 0, Y: -1, Z: 0},
				Up:             math3d.Vec3{X: 0, Y: 0, Z: -1},
				Color:          math3d.Vec3One(),
				Intensity:      24,
				Range:          12,
				InnerConeAngle: math3d.DegToRad(30),
				OuterConeAngle: math3d.DegToRad(45),
				Projector:      makeQuadCookieNRGBA(),
			}},
		}
		compareLightmap(t, scene, Options{
			Resolution: 16, TexelsPerUnit: 2, Padding: 1,
			Samples: 4, DirectOnly: true, Denoise: DenoiseNone, Dilation: 0, Seed: 11, Workers: 2,
		}, 0.01, 0.02)
	})

	// 2. Combined scene: textured albedo (UVTransform + MirrorRepeat), textured emissive,
	// vertex-colored bounce wall, triplanar-textured rotated box, and spot light projector cookie.
	t.Run("combined_lightmap_and_probes", func(t *testing.T) {
		albedoTex := makeCheckerNRGBA(4, 4,
			color.NRGBA{R: 235, G: 60, B: 30, A: 255},
			color.NRGBA{R: 200, G: 190, B: 40, A: 255},
		)
		emissiveTex := image.NewNRGBA(image.Rect(0, 0, 4, 2))
		for y := range 2 {
			for x := range 4 {
				if x < 2 {
					emissiveTex.SetNRGBA(x, y, color.NRGBA{R: 255, G: 120, B: 30, A: 255})
				} else {
					emissiveTex.SetNRGBA(x, y, color.NRGBA{R: 40, G: 160, B: 255, A: 255})
				}
			}
		}
		triTex := makeCheckerNRGBA(4, 4,
			color.NRGBA{R: 50, G: 210, B: 90, A: 255},
			color.NRGBA{R: 40, G: 90, B: 220, A: 255},
		)

		vcWall := makeQuadMesh(2, 3)
		vcWall.LinearColors = []math3d.Vec4{
			{X: 0.9, Y: 0.15, Z: 0.15, W: 1},
			{X: 0.15, Y: 0.85, Z: 0.2, W: 1},
			{X: 0.2, Y: 0.3, Z: 0.95, W: 1},
			{X: 0.95, Y: 0.8, Z: 0.15, W: 1},
		}

		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object:   "floor",
					Mesh:     makeQuadMesh(4, 4),
					World:    math3d.Mat4Identity(),
					Material: Material{BaseColor: math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75}, Roughness: 1},
				},
				{
					Object: "textured_wall",
					Mesh:   makeQuadMesh(2, 4),
					World:  math3d.Translate(math3d.Vec3{X: -3.5, Y: 2, Z: 0}).Mul(math3d.RotateZ(-math.Pi / 2)),
					Material: Material{
						BaseColor:        math3d.Vec3One(),
						BaseColorTexture: albedoTex,
						UVTransform:      render3d.UVTransform{Scale: [2]float32{2.0, 1.5}, Offset: [2]float32{0.25, 0.1}},
						Samplers: TextureSamplers{BaseColor: &render3d.SamplerOptions{
							AddressU: gpu.AddressMirrorRepeat,
							AddressV: gpu.AddressClampToEdge,
						}},
						DoubleSided: true,
						Roughness:   1,
					},
				},
				{
					Object: "vc_wall",
					Mesh:   vcWall,
					World:  math3d.Translate(math3d.Vec3{X: 0, Y: 2, Z: -3.5}).Mul(math3d.RotateX(math.Pi / 2)),
					Material: Material{
						BaseColor:    math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9},
						VertexColors: true,
						DoubleSided:  true,
						Roughness:    1,
					},
				},
				{
					Object: "triplanar_box",
					Mesh:   makeBoxMesh(0.7, 1.0, 0.7),
					World:  math3d.Translate(math3d.Vec3{X: 1.0, Y: 1.0, Z: 0.5}).Mul(math3d.RotateY(0.6)),
					Material: Material{
						BaseColor:        math3d.Vec3One(),
						BaseColorTexture: triTex,
						Triplanar:        true,
						UVTransform:      render3d.UVTransform{Scale: [2]float32{0.75, 0.75}, Offset: [2]float32{0.1, 0.2}},
						Roughness:        1,
					},
				},
				{
					Object: "textured_emissive",
					Mesh:   makeQuadMesh(1.0, 1.0),
					World:  math3d.Translate(math3d.Vec3{X: -1.0, Y: 3.0, Z: 0.5}).Mul(math3d.RotateX(math.Pi)),
					Material: Material{
						Emissive:        math3d.Vec3{X: 3.5, Y: 3.5, Z: 3.5},
						EmissiveTexture: emissiveTex,
						UVTransform:     render3d.UVTransform{Scale: [2]float32{1.0, 1.0}, Offset: [2]float32{0.1, 0.0}},
						Roughness:       1,
					},
				},
			},
			Lights: []StaticLight{
				{
					Kind:      LightDirectional,
					Direction: math3d.Vec3{X: -0.4, Y: -1.0, Z: -0.3}.Norm(),
					Color:     math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.9},
					Intensity: 2.5,
				},
				{
					Kind:           LightSpot,
					Position:       math3d.Vec3{X: 1.5, Y: 3.2, Z: 1.2},
					Direction:      math3d.Vec3{X: -0.3, Y: -1.0, Z: -0.3}.Norm(),
					Up:             math3d.Vec3{X: 0, Y: 0, Z: -1},
					Color:          math3d.Vec3One(),
					Intensity:      18.0,
					Range:          10.0,
					InnerConeAngle: math3d.DegToRad(20),
					OuterConeAngle: math3d.DegToRad(40),
					Projector:      makeQuadCookieNRGBA(),
				},
			},
			Sky: Sky{
				Enabled:    true,
				SolidColor: math3d.Vec3{X: 0.15, Y: 0.2, Z: 0.3},
				Intensity:  0.8,
			},
		}

		compareLightmap(t, scene, Options{
			Resolution: 16, TexelsPerUnit: 2, Padding: 1,
			Samples: 16, Bounces: 2, Directional: true,
			Denoise: DenoiseNone, Dilation: 0, Seed: 73, Workers: 2,
		}, 0.08, 0.18)

		// Verify BakeLightProbeGrid also runs on GPU RayQuery and matches CPU.
		bvh, _, err := buildSceneBVH(scene)
		if err != nil {
			t.Fatal(err)
		}
		bounds := math3d.AABB{
			Min: math3d.Vec3{X: -2.0, Y: 0.6, Z: -2.0},
			Max: math3d.Vec3{X: 2.0, Y: 2.2, Z: 2.0},
		}
		counts := [3]int{2, 2, 2}
		probeCPUOpts := Options{ProbeSamples: 64, Bounces: 2, Seed: 73, Workers: 2}
		cpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, counts, probeCPUOpts)
		if err != nil {
			t.Fatalf("CPU BakeLightProbeGrid: %v", err)
		}
		probeGPUOpts := probeCPUOpts
		probeGPUOpts.GPUDevice = sr.Device()
		probeGPUOpts.GPUWaiter = sr
		gpuGrid, err := BakeLightProbeGrid(bvh, scene, bounds, counts, probeGPUOpts)
		if err != nil {
			t.Fatalf("GPU BakeLightProbeGrid: %v", err)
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
		if !(totalCPU > 0) || !(totalDiff <= 0.12*totalCPU) {
			t.Fatalf("GPU RayQuery textured probe grid differed from CPU: diff=%v total=%v (%.2f%%)",
				totalDiff, totalCPU, 100*totalDiff/max(totalCPU, 1e-6))
		}
	})

	// 3. AlphaBlend material with a GPU device must fall back cleanly to CPU and populate FallbackReason.
	t.Run("alpha_blend_fallback_stats", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: makeQuadMesh(2, 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{
					Object: "glass",
					Mesh:   makeQuadMesh(1, 1),
					World:  math3d.Translate(math3d.Vec3{Y: 1}),
					Material: Material{
						BaseColor: math3d.Vec3{X: 0.7, Y: 0.9, Z: 1.0},
						AlphaMode: render3d.AlphaBlend,
						Alpha:     0.5,
					},
				},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		res, err := Bake(scene, Options{
			Resolution: 16, Samples: 4, DirectOnly: true, Denoise: DenoiseNone, Seed: 5, Workers: 2,
			GPUDevice: sr.Device(), GPUWaiter: sr,
		})
		if err != nil {
			t.Fatalf("AlphaBlend fallback Bake: %v", err)
		}
		if res.Stats.Device != "cpu" || res.Stats.FallbackReason == "" {
			t.Fatalf("expected CPU fallback with reason for AlphaBlend, got Device=%q FallbackReason=%q", res.Stats.Device, res.Stats.FallbackReason)
		}
	})

	// 4. AlphaMask cutouts using vertex alpha and triplanar textured alpha must run on GPU RayQuery and match CPU.
	t.Run("alphamask_vertex_alpha_and_triplanar", func(t *testing.T) {
		maskTex := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		maskTex.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		maskTex.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
		maskTex.SetNRGBA(0, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
		maskTex.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

		vcBlocker := makeQuadMesh(1.4, 2.0)
		vcBlocker.LinearColors = []math3d.Vec4{
			{X: 1, Y: 1, Z: 1, W: 1.0},
			{X: 1, Y: 1, Z: 1, W: 1.0},
			{X: 1, Y: 1, Z: 1, W: 0.0},
			{X: 1, Y: 1, Z: 1, W: 0.0},
		}

		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: makeQuadMesh(3, 3), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{
					Object: "vc_cutout",
					Mesh:   vcBlocker,
					World:  math3d.Translate(math3d.Vec3{X: -1.2, Y: 1.2, Z: 0}),
					Material: Material{
						BaseColor:    math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
						AlphaMode:    render3d.AlphaMask,
						Alpha:        1,
						AlphaCutoff:  0.5,
						VertexColors: true,
						DoubleSided:  true,
					},
				},
				{
					Object: "triplanar_cutout",
					Mesh:   makeQuadMesh(1.4, 2.0),
					World:  math3d.Translate(math3d.Vec3{X: 1.2, Y: 1.2, Z: 0}).Mul(math3d.RotateY(0.4)),
					Material: Material{
						BaseColor:        math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
						BaseColorTexture: maskTex,
						AlphaMode:        render3d.AlphaMask,
						Alpha:            1,
						AlphaCutoff:      0.5,
						Triplanar:        true,
						UVTransform:      render3d.UVTransform{Scale: [2]float32{0.5, 0.5}},
						Samplers: TextureSamplers{BaseColor: &render3d.SamplerOptions{
							MagFilter: gpu.FilterNearest,
						}},
						DoubleSided: true,
					},
				},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 4,
			}},
		}
		compareLightmap(t, scene, Options{
			Resolution: 16, TexelsPerUnit: 2, Padding: 1,
			Samples: 4, DirectOnly: true, Denoise: DenoiseNone, Dilation: 0, Seed: 19, Workers: 2,
		}, 0.02, 0.05)
	})

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func cameraMeanRGB(pix []math3d.Vec3) math3d.Vec3 {
	if len(pix) == 0 {
		return math3d.Vec3{}
	}
	var sum math3d.Vec3
	for _, c := range pix {
		sum = sum.Add(c)
	}
	return sum.Scale(1 / float32(len(pix)))
}

func testRayQueryCameraPBRScene() (*Scene, *scene3d.Camera) {
	albedoTex := makeCheckerNRGBA(4, 4,
		color.NRGBA{R: 230, G: 70, B: 40, A: 255},
		color.NRGBA{R: 210, G: 200, B: 60, A: 255},
	)
	mrTex := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	mrTex.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 90, B: 220, A: 255})
	mrTex.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 200, B: 40, A: 255})
	mrTex.SetNRGBA(0, 1, color.NRGBA{R: 255, G: 200, B: 40, A: 255})
	mrTex.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 90, B: 220, A: 255})

	occTex := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			occTex.SetNRGBA(x, y, color.NRGBA{R: 180, G: 180, B: 180, A: 255})
		}
	}

	vcWall := makeQuadMesh(2.5, 2.5)
	vcWall.LinearColors = []math3d.Vec4{
		{X: 0.9, Y: 0.2, Z: 0.2, W: 1},
		{X: 0.2, Y: 0.85, Z: 0.25, W: 1},
		{X: 0.2, Y: 0.35, Z: 0.95, W: 1},
		{X: 0.9, Y: 0.8, Z: 0.2, W: 1},
	}

	scene := &Scene{
		Meshes: []StaticMesh{
			{
				Object: "floor",
				Mesh:   makeQuadMesh(4, 4),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:         math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75},
					Roughness:         0.65,
					OcclusionTexture:  occTex,
					OcclusionStrength: 0.5,
				},
			},
			{
				Object: "back_wall",
				Mesh:   vcWall,
				World:  math3d.Translate(math3d.Vec3{X: 0, Y: 2.0, Z: -2.2}).Mul(math3d.RotateX(math.Pi / 2)),
				Material: Material{
					BaseColor:    math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9},
					Roughness:    0.8,
					VertexColors: true,
					DoubleSided:  true,
				},
			},
			{
				Object: "textured_metal_box",
				Mesh:   makeBoxMesh(0.65, 0.75, 0.65),
				World:  math3d.Translate(math3d.Vec3{X: -0.9, Y: 0.75, Z: 0.1}).Mul(math3d.RotateY(0.45)),
				Material: Material{
					BaseColor:                math3d.Vec3One(),
					BaseColorTexture:         albedoTex,
					Metallic:                 0.9,
					Roughness:                0.8,
					MetallicRoughnessTexture: mrTex,
					UVTransform:              render3d.UVTransform{Scale: [2]float32{2, 2}},
				},
			},
			{
				Object: "triplanar_box",
				Mesh:   makeBoxMesh(0.55, 0.55, 0.55),
				World:  math3d.Translate(math3d.Vec3{X: 0.95, Y: 0.55, Z: 0.25}).Mul(math3d.RotateY(-0.5)),
				Material: Material{
					BaseColor:        math3d.Vec3One(),
					BaseColorTexture: albedoTex,
					Roughness:        0.35,
					Metallic:         0.2,
					Triplanar:        true,
				},
			},
			{
				Object: "emissive_panel",
				Mesh:   makeQuadMesh(0.6, 0.6),
				World:  math3d.Translate(math3d.Vec3{X: 0, Y: 2.8, Z: 0}).Mul(math3d.RotateX(math.Pi)),
				Material: Material{
					Emissive:    math3d.Vec3{X: 3.0, Y: 2.8, Z: 2.5},
					Roughness:   1,
					DoubleSided: true,
				},
			},
			{
				Object: "unlit_sign",
				Mesh:   makeQuadMesh(0.3, 0.3),
				World:  math3d.Translate(math3d.Vec3{X: 0, Y: 1.4, Z: -1.8}).Mul(math3d.RotateX(math.Pi / 2)),
				Material: Material{
					BaseColor:   math3d.Vec3{X: 0.1, Y: 0.7, Z: 0.9},
					Unlit:       true,
					DoubleSided: true,
				},
			},
		},
		Lights: []StaticLight{
			{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{X: -0.4, Y: -1.0, Z: -0.5}.Norm(),
				Color:     math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.9},
				Intensity: 2.0,
			},
			{
				Kind:      LightPoint,
				Position:  math3d.Vec3{X: -1.8, Y: 2.2, Z: 1.4},
				Color:     math3d.Vec3{X: 1.0, Y: 0.75, Z: 0.55},
				Intensity: 12.0,
				Range:     8.0,
			},
			{
				Kind:           LightSpot,
				Position:       math3d.Vec3{X: 1.8, Y: 2.6, Z: 1.4},
				Direction:      math3d.Vec3{X: -0.4, Y: -1.0, Z: -0.4}.Norm(),
				Up:             math3d.Vec3{X: 0, Y: 0, Z: -1},
				Color:          math3d.Vec3{X: 0.85, Y: 0.95, Z: 1.0},
				Intensity:      16.0,
				Range:          10.0,
				InnerConeAngle: math3d.DegToRad(20),
				OuterConeAngle: math3d.DegToRad(40),
				Projector:      makeQuadCookieNRGBA(),
			},
			{
				Kind:      LightArea,
				Position:  math3d.Vec3{X: 0.2, Y: 2.6, Z: 0.8},
				Direction: math3d.Vec3{Y: -1},
				Right:     math3d.Vec3{X: 1},
				Width:     0.9,
				Height:    0.6,
				Color:     math3d.Vec3{X: 1.0, Y: 0.92, Z: 0.85},
				Intensity: 8.0,
			},
		},
		Sky: Sky{
			Enabled:  true,
			Gradient: true,
			Zenith:   math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8},
			Horizon:  math3d.Vec3{X: 0.6, Y: 0.65, Z: 0.7},
			Ground:   math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.4, Y: 1.6, Z: 3.6}, math3d.DegToRad(50), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.8, Z: 0}, math3d.Vec3Up())
	return scene, cam
}

func TestRayQueryFullCameraMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	scene, cam := testRayQueryCameraPBRScene()
	rt := buildTestRayTracerForScene(t, scene)
	baseOpts := CameraRenderOptions{
		Width:   16,
		Height:  12,
		Samples: 16,
		Bounces: 3,
		Seed:    17,
		Workers: 2,
	}
	if !rt.canUseFullRayQueryCamera(baseOpts, nil) {
		t.Fatalf("expected PBR scene to use full GPU camera path, got fallback reason %q", rt.rayQueryCameraFallbackReason(baseOpts, nil))
	}

	// 1. Multi-bounce textured + multi-light PBR scene.
	t.Run("pbr_multilight_textured", func(t *testing.T) {
		cpuImg, err := renderSceneCamera(scene, cam, baseOpts)
		if err != nil {
			t.Fatalf("CPU renderSceneCamera: %v", err)
		}
		gpuOpts := baseOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuImg, err := renderSceneCamera(scene, cam, gpuOpts)
		if err != nil {
			t.Fatalf("GPU full renderSceneCamera: %v", err)
		}
		if gpuImg.HardwareReadbacks != 1 {
			t.Fatalf("expected 1 GPU readback for full GPU camera path on %dx%d, got %d", baseOpts.Width, baseOpts.Height, gpuImg.HardwareReadbacks)
		}
		for i, px := range gpuImg.Pix {
			if !isFiniteVec3(px) {
				t.Fatalf("pixel %d non-finite GPU radiance %v", i, px)
			}
		}
		meanCPU := cameraMeanRGB(cpuImg.Pix)
		meanGPU := cameraMeanRGB(gpuImg.Pix)
		relErr := meanCPU.Sub(meanGPU).Len() / max(meanCPU.Len(), 1e-4)
		if !(relErr <= 0.05) {
			t.Fatalf("GPU full camera mean %v deviates from CPU %v by %.2f%% (want <= 5%%)", meanGPU, meanCPU, relErr*100)
		}

		// Determinism: repeated run with same Seed must be bit-identical.
		gpuImg2, err := renderSceneCamera(scene, cam, gpuOpts)
		if err != nil {
			t.Fatalf("GPU full renderSceneCamera repeat: %v", err)
		}
		for i := range gpuImg.Pix {
			if gpuImg.Pix[i] != gpuImg2.Pix[i] {
				t.Fatalf("non-deterministic GPU full camera pixel %d: %v vs %v", i, gpuImg.Pix[i], gpuImg2.Pix[i])
			}
		}
	})

	// 2. DirectOnly mode (1 environment bounce + direct lights + sky background).
	t.Run("direct_only", func(t *testing.T) {
		opts := baseOpts
		opts.DirectOnly = true
		cpuImg, err := renderSceneCamera(scene, cam, opts)
		if err != nil {
			t.Fatalf("CPU DirectOnly: %v", err)
		}
		gpuOpts := opts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuImg, err := renderSceneCamera(scene, cam, gpuOpts)
		if err != nil {
			t.Fatalf("GPU DirectOnly: %v", err)
		}
		meanCPU := cameraMeanRGB(cpuImg.Pix)
		meanGPU := cameraMeanRGB(gpuImg.Pix)
		relErr := meanCPU.Sub(meanGPU).Len() / max(meanCPU.Len(), 1e-4)
		if !(relErr <= 0.05) {
			t.Fatalf("GPU DirectOnly mean %v deviates from CPU %v by %.2f%% (want <= 5%%)", meanGPU, meanCPU, relErr*100)
		}
	})

	// 3. A render that records a pass must route to the wavefront fallback, which keeps the exact Sobol stratification of the CPU.
	t.Run("recorded_pass_routes_to_wavefront", func(t *testing.T) {
		sobolOpts := baseOpts
		sobolOpts.Samples = 4
		sobolOpts.Sampler, sobolOpts.Passes = CameraSamplerSobol, PassDepth
		if rt.canUseFullRayQueryCamera(sobolOpts, nil) {
			t.Fatal("expected a recorded pass to fall back to wavefront path")
		}
		if reason := rt.rayQueryCameraFallbackReason(sobolOpts, nil); reason == "" {
			t.Fatal("expected non-empty fallback reason for a recorded pass")
		}
		cpuImg, err := renderSceneCamera(scene, cam, sobolOpts)
		if err != nil {
			t.Fatalf("CPU Sobol: %v", err)
		}
		gpuOpts := sobolOpts
		gpuOpts.GPUDevice = sr.Device()
		gpuOpts.GPUWaiter = sr
		gpuImg, err := renderSceneCamera(scene, cam, gpuOpts)
		if err != nil {
			t.Fatalf("GPU Sobol wavefront: %v", err)
		}
		var total, delta float32
		for i, c := range cpuImg.Pix {
			total += c.Len()
			delta += c.Sub(gpuImg.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.01*total) {
			t.Fatalf("GPU Sobol wavefront diff %v over %v (want < 1%%)", delta, total)
		}
	})

	// 4. Non-storage-budget build errors (e.g. non-finite vertex) must propagate rather than silently falling back.
	t.Run("non_budget_scene_error_propagates", func(t *testing.T) {
		badRT := &rayTracer{
			bvh: &BVH{},
			tris: []bvhTriangle{{
				v0: math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0},
				e1: math3d.Vec3{X: 1, Y: 0, Z: 0},
				e2: math3d.Vec3{X: 0, Y: 1, Z: 0},
			}},
			materials: []Material{{BaseColor: math3d.Vec3One(), Roughness: 1}},
			device:    &rqKept{},
		}
		out := &CameraImage{Width: 4, Height: 4, Pix: make([]math3d.Vec3, 16)}
		used, err := badRT.renderCameraFullRayQuery(out, math3d.Mat4Identity(), CameraRenderOptions{
			Width: 4, Height: 4, Samples: 1, Bounces: 1, Seed: 1, Workers: 1,
		}, nil, sr.Device(), sr.WaitIdle, nil)
		if err == nil || used {
			t.Fatalf("expected non-budget error to propagate with used=false, got used=%v err=%v", used, err)
		}

		// With HardwareWholePaths the CPU draws the scene instead, and the image says why.
		opts := CameraRenderOptions{Width: 4, Height: 4, Samples: 1, Bounces: 1, Seed: 1, Workers: 1, HardwareWholePaths: true}
		used, whole := badRT.renderCameraRayQuery(out, math3d.Mat4Identity(), opts, nil, sr.Device(), sr.WaitIdle, nil)
		if want := "the GPU failed: " + err.Error(); whole != nil || used || out.FallbackReason != want {
			t.Errorf("with HardwareWholePaths: used %v, error %v, fallback %q; want the CPU and %q", used, whole, out.FallbackReason, want)
		}
	})

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestRayQueryWavefrontCameraShardedDoubleBufferedMatchesCPU(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()

	// Dispersion exercises the sharded double-buffered wavefront fallback; 64x48 = 3072 > 2048 pixels exercises 2 double-buffered slots.
	scene := cornerScene()
	scene.Meshes[len(scene.Meshes)-1].Material.Dispersion = 0.3
	cpuOpts := CameraRenderOptions{
		Width:   64,
		Height:  48,
		Samples: 2,
		Bounces: 2,
		Seed:    23,
		Workers: 4,
	}
	cpuImg, err := renderSceneCamera(scene, cornerCamera(), cpuOpts)
	if err != nil {
		t.Fatalf("CPU renderSceneCamera: %v", err)
	}

	gpuOpts4 := cpuOpts
	gpuOpts4.GPUDevice = sr.Device()
	gpuOpts4.GPUWaiter = sr
	gpuImg4, err := renderSceneCamera(scene, cornerCamera(), gpuOpts4)
	if err != nil {
		t.Fatalf("GPU wavefront (4 workers): %v", err)
	}
	if gpuImg4.HardwareReadbacks == 0 {
		t.Fatal("expected HardwareReadbacks > 0 for wavefront RayQuery RenderCamera")
	}

	var total, delta float32
	for i, c := range cpuImg.Pix {
		g := gpuImg4.Pix[i]
		if !isFiniteVec3(g) {
			t.Fatalf("pixel %d non-finite GPU radiance %v", i, g)
		}
		total += c.Len()
		delta += c.Sub(g).Len()
	}
	if !(total > 0 && delta < 0.01*total) {
		t.Fatalf("wavefront RayQuery RenderCamera diff %v over %v (want < 1%%)", delta, total)
	}

	// Determinism across worker counts: Workers=1 vs Workers=4 must be bit-identical.
	gpuOpts1 := gpuOpts4
	gpuOpts1.Workers = 1
	gpuImg1, err := renderSceneCamera(scene, cornerCamera(), gpuOpts1)
	if err != nil {
		t.Fatalf("GPU wavefront (1 worker): %v", err)
	}
	for i := range gpuImg4.Pix {
		if gpuImg4.Pix[i] != gpuImg1.Pix[i] {
			t.Fatalf("wavefront worker determinism mismatch at pixel %d: w4=%v w1=%v", i, gpuImg4.Pix[i], gpuImg1.Pix[i])
		}
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestRayQueryCameraMetalSpeedup512(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 512x512 GPU vs CPU speedup test in -short mode")
	}
	beforeRes := render3d.ResourceSummary()

	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skipf("hardware GPU renderer unavailable: %v", err)
	}
	defer hw.Close()
	if !hw.Device().SupportsRayQuery() || !hw.Device().SupportsCompute() {
		t.Skip("hardware GPU device does not support RayQuery compute")
	}

	scene, cam := testRayQueryCameraPBRScene()
	baseOpts := CameraRenderOptions{
		Width:   512,
		Height:  512,
		Samples: 16,
		Bounces: 3,
		Seed:    42,
	}

	t0 := time.Now()
	cpuImg, err := renderSceneCamera(scene, cam, baseOpts)
	cpuDur := time.Since(t0)
	if err != nil {
		t.Fatalf("CPU 512x512 renderSceneCamera: %v", err)
	}

	gpuOpts := baseOpts
	gpuOpts.Hardware = hw
	gpuOpts.HardwareRayQuery = true

	// Warm up shader compilation / pipeline cache outside the timed run.
	warmOpts := gpuOpts
	warmOpts.Width, warmOpts.Height, warmOpts.Samples = 16, 16, 1
	if _, err := renderSceneCamera(scene, cam, warmOpts); err != nil {
		t.Fatalf("GPU warmup renderSceneCamera: %v", err)
	}

	t1 := time.Now()
	gpuImg, err := renderSceneCamera(scene, cam, gpuOpts)
	gpuDur := time.Since(t1)
	if err != nil {
		t.Fatalf("GPU 512x512 renderSceneCamera: %v", err)
	}

	meanCPU := cameraMeanRGB(cpuImg.Pix)
	meanGPU := cameraMeanRGB(gpuImg.Pix)
	relErr := meanCPU.Sub(meanGPU).Len() / max(meanCPU.Len(), 1e-4)
	speedup := float64(cpuDur) / max(float64(gpuDur), 1)
	t.Logf("512x512 16spp 3-bounce (%s): CPU=%v GPU=%v speedup=%.2fx readbacks=%d meanCPU=%v meanGPU=%v relErr=%.2f%%",
		hw.Device().Adapter().API, cpuDur, gpuDur, speedup, gpuImg.HardwareReadbacks, meanCPU, meanGPU, relErr*100)

	if !(relErr <= 0.05) {
		t.Fatalf("Metal 512x512 GPU mean %v deviates from CPU %v by %.2f%% (want <= 5%%)", meanGPU, meanCPU, relErr*100)
	}
	if gpuDur >= cpuDur {
		t.Fatalf("GPU RayQuery (%v) was not faster than CPU (%v) at 512x512", gpuDur, cpuDur)
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}
