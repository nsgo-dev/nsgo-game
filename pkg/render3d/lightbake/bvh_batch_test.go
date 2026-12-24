package lightbake

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

func openTestGPU(t *testing.T) *gpu.HardwareRenderer {
	t.Helper()
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { hw.Close() })
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	return hw
}

func TestBatchTraceWGSLCompiles(t *testing.T) {
	if _, err := gpu.CompileWGSL(batchTraceWGSL); err != nil {
		t.Fatalf("CompileWGSL(batchTraceWGSL): %v", err)
	}
	if _, err := gpu.CompileWGSL(traceWGSL); err != nil {
		t.Fatalf("CompileWGSL(traceWGSL): %v", err)
	}
	if _, err := gpu.CompileWGSL(lightingWGSL); err != nil {
		t.Fatalf("CompileWGSL(lightingWGSL): %v", err)
	}
}

// The slab test's inverse direction must be exactly the chosen lane. A vector select lowered to mix returned 0 or NaN for these lanes on AMD GPUs and NaN for the zero lanes on Apple GPUs (nsgo-dev/nsgo#5629, #5031).
func TestRayInverseWGSLReturnsChosenLanes(t *testing.T) {
	hw := openTestGPU(t)
	dev := hw.Device()
	const src = tracePrelude + `
@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
 let lane = u32(p.x);
 let bits = bitcast<u32>(rayInverse(rays[lane/3u].xyz)[lane%3u]) + u32(tree[0].w);
 return vec4<f32>(f32(bits & 255u), f32((bits >> 8u) & 255u), f32((bits >> 16u) & 255u), f32(bits >> 24u))/255.0;
}
`
	dirs := []math3d.Vec3{{Z: -1}, {X: 0.5, Y: -2}, {X: 4, Z: 1}, {X: 0.125, Y: -0.25, Z: -8}}
	var want []float32
	rays := make([]byte, 0, 16*len(dirs))
	for _, d := range dirs {
		for _, c := range [...]float32{d.X, d.Y, d.Z, 0} {
			rays = binary.LittleEndian.AppendUint32(rays, math.Float32bits(c))
		}
		for _, c := range [...]float32{d.X, d.Y, d.Z} {
			if c == 0 {
				want = append(want, 1e30)
			} else {
				want = append(want, 1/c)
			}
		}
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: 16, Usage: gpu.UsageStorage, Data: make([]byte, 16)})
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	rayBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(len(rays)), Usage: gpu.UsageStorage, Data: rays})
	if err != nil {
		t.Fatal(err)
	}
	defer rayBuf.Close()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{Width: uint32(len(want)), Height: 1, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc})
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Close()
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer layout.Close()
	group, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{{Binding: 0, Buffer: tree}, {Binding: 1, Buffer: rayBuf}})
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:     []*gpu.BindGroupLayout{layout},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
		SampleCount: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: tex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, group)
	pass.Draw(3, 0)
	pass.End()
	dev.Submit(enc.Finish())
	var pixels []byte
	var readErr error
	dev.ReadTexture(tex, gpu.TextureRegion{}, func(data []byte, e error) { pixels, readErr = data, e })
	hw.WaitIdle()
	if err := hw.LastError(); err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(pixels) != 4*len(want) {
		t.Fatalf("read %d bytes, want %d", len(pixels), 4*len(want))
	}
	for i, w := range want {
		if got := math.Float32frombits(binary.LittleEndian.Uint32(pixels[4*i:])); got != w {
			t.Errorf("direction %v lane %d: rayInverse = %v, want %v", dirs[i/3], i%3, got, w)
		}
	}
}

func TestNewBVHValidationAndIndexing(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	t.Run("rejects invalid inputs", func(t *testing.T) {
		validPos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
		cases := []struct {
			name string
			pos  []math3d.Vec3
			idx  []uint32
		}{
			{"indices not multiple of 3", validPos, []uint32{0, 1}},
			{"unindexed positions not multiple of 3", validPos[:2], nil},
			{"index out of range", validPos, []uint32{0, 1, 3}},
			{"max uint32 index", validPos, []uint32{0, 1, math.MaxUint32}},
			{"nan vertex indexed", []math3d.Vec3{{X: nan}, {X: 1}, {Y: 1}}, []uint32{0, 1, 2}},
			{"inf vertex indexed", []math3d.Vec3{{X: 0}, {Y: inf}, {Z: 1}}, []uint32{0, 1, 2}},
			{"neg inf vertex unindexed", []math3d.Vec3{{X: 0}, {X: 1}, {Z: ninf}}, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := NewBVH(tc.pos, tc.idx); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})

	t.Run("empty and degenerate inputs", func(t *testing.T) {
		empties := []struct {
			name string
			pos  []math3d.Vec3
			idx  []uint32
		}{
			{"nil both", nil, nil},
			{"empty slices", []math3d.Vec3{}, []uint32{}},
			{"empty indices with positions", []math3d.Vec3{{X: 1}, {Y: 1}}, []uint32{}},
			{"all degenerate", []math3d.Vec3{{X: 0}, {X: 1}, {X: 2}}, []uint32{0, 1, 2}},
		}
		r := Ray{Origin: math3d.Vec3{Z: -1}, Dir: math3d.Vec3{Z: 1}}
		for _, tc := range empties {
			t.Run(tc.name, func(t *testing.T) {
				bvh, err := NewBVH(tc.pos, tc.idx)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if _, ok := bvh.Intersect(r, 0, 100); ok {
					t.Fatal("expected miss on empty BVH")
				}
				if bvh.Occluded(r, 0, 100) {
					t.Fatal("expected unoccluded on empty BVH")
				}
			})
		}
	})

	t.Run("preserves original triangle indices across degenerate skip and double-sided hits", func(t *testing.T) {
		pos := []math3d.Vec3{
			// Tri 0: degenerate collinear
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0},
			// Tri 1: at z = 2
			{X: -1, Y: -1, Z: 2}, {X: 1, Y: -1, Z: 2}, {X: 0, Y: 1, Z: 2},
			// Tri 2: at z = 5
			{X: -1, Y: -1, Z: 5}, {X: 1, Y: -1, Z: 5}, {X: 0, Y: 1, Z: 5},
		}
		// Unindexed (indices == nil)
		bvh, err := NewBVH(pos, nil)
		if err != nil {
			t.Fatalf("NewBVH: %v", err)
		}
		// Front face hit on Tri 1
		h, ok := bvh.Intersect(Ray{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}}, 0, 10)
		if !ok || h.TriIdx != 1 || !(math.Abs(float64(h.T-2)) <= 1e-5) {
			t.Fatalf("front hit = %+v, ok=%v; want TriIdx=1 T=2", h, ok)
		}
		if !(h.FaceNormal.Dot(math3d.Vec3{Z: 1}) < 0) {
			t.Fatalf("front FaceNormal %v should oppose ray +Z", h.FaceNormal)
		}
		// Back face hit on Tri 2 (double-sided)
		h2, ok := bvh.Intersect(Ray{Origin: math3d.Vec3{Z: 8}, Dir: math3d.Vec3{Z: -1}}, 0, 10)
		if !ok || h2.TriIdx != 2 || !(math.Abs(float64(h2.T-3)) <= 1e-5) {
			t.Fatalf("back hit = %+v, ok=%v; want TriIdx=2 T=3", h2, ok)
		}
		if !(h2.FaceNormal.Dot(math3d.Vec3{Z: -1}) < 0) {
			t.Fatalf("back FaceNormal %v should oppose ray -Z", h2.FaceNormal)
		}
	})
}

func TestTraceBatchValidationAndEdgeCases(t *testing.T) {
	pos := []math3d.Vec3{
		{X: -1, Y: -1, Z: 2}, {X: 1, Y: -1, Z: 2}, {X: 0, Y: 1, Z: 2},
		{X: -1, Y: -1, Z: 4}, {X: 1, Y: -1, Z: 4}, {X: 0, Y: 1, Z: 4},
	}
	idx := []uint32{0, 1, 2, 3, 4, 5}
	bvh, err := NewBVH(pos, idx)
	if err != nil {
		t.Fatal(err)
	}

	// Slice length validation
	rays2 := []Ray{{Origin: math3d.Vec3{}, Dir: math3d.Vec3{Z: 1}}, {Origin: math3d.Vec3{}, Dir: math3d.Vec3{Z: 1}}}
	if err := bvh.TraceBatch(nil, rays2, nil, nil, false, make([]Hit, 1)); err == nil {
		t.Fatal("expected error for short out slice")
	}
	if err := bvh.TraceBatch(nil, rays2, []float32{0}, nil, false, make([]Hit, 2)); err == nil {
		t.Fatal("expected error for mismatched tMin")
	}
	if err := bvh.TraceBatch(nil, rays2, nil, []float32{10}, false, make([]Hit, 2)); err == nil {
		t.Fatal("expected error for mismatched tMax")
	}
	// Empty rays is a no-op
	if err := bvh.TraceBatch(nil, nil, nil, nil, false, nil); err != nil {
		t.Fatalf("empty TraceBatch: %v", err)
	}

	// Nil and empty BVH overwrite stale out entries with misses
	var nilBVH *BVH
	emptyBVH, err := NewBVH(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []*BVH{nilBVH, emptyBVH} {
		out := []Hit{{TriIdx: 7, T: 3}, {TriIdx: 9, T: 5}}
		if err := b.TraceBatch(nil, rays2, nil, nil, false, out); err != nil {
			t.Fatalf("empty/nil TraceBatch: %v", err)
		}
		for i, h := range out {
			if h.TriIdx != -1 || h.T != 0 {
				t.Fatalf("out[%d] = %+v, want Hit{TriIdx:-1}", i, h)
			}
		}
	}

	// Edge-case ray batch: compare CPU vs GPU
	nan := float32(math.NaN())
	pinf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	edgeRays := []Ray{
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // normal hit tri 0 at t=2
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // tMin > tMax -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // negative tMax (0 > -1) -> miss
		{Origin: math3d.Vec3{Z: 6}, Dir: math3d.Vec3{Z: 1}},   // negative range [-5, -1] hits behind origin (tri 1 at t=-2, tri 0 at t=-4 -> closest is -4!)
		{Origin: math3d.Vec3{Z: 2}, Dir: math3d.Vec3{Z: 1}},   // tMin == tMax == 0 -> exact on-surface hit tri 0 at t=0
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{}},       // zero direction -> miss
		{Origin: math3d.Vec3{X: nan}, Dir: math3d.Vec3{Z: 1}}, // NaN origin -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{X: nan}}, // NaN dir -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // NaN tMin -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // NaN tMax -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // [-Inf, +Inf] -> hit tri 0 at t=2
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // [+Inf, +Inf] -> miss
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},   // [-Inf, -Inf] -> miss
		{Origin: math3d.Vec3{X: pinf}, Dir: math3d.Vec3{Z: 1}},
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: pinf}},
		{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1e38}}, // finite overflow ray (det overflows float32) -> miss
	}
	edgeTMin := []float32{0, 5, 0, -5, 0, 0, 0, 0, nan, 0, ninf, pinf, ninf, 0, 0, 0}
	edgeTMax := []float32{10, 2, -1, -1, 0, 10, 10, 10, 10, nan, pinf, pinf, ninf, 10, 10, 10}

	for _, anyHit := range []bool{false, true} {
		cpuOut := make([]Hit, len(edgeRays))
		// Pre-fill with stale values to ensure misses overwrite cleanly.
		for i := range cpuOut {
			cpuOut[i] = Hit{TriIdx: 99, T: 42}
		}
		if err := bvh.TraceBatch(nil, edgeRays, edgeTMin, edgeTMax, anyHit, cpuOut); err != nil {
			t.Fatalf("CPU TraceBatch(anyHit=%v): %v", anyHit, err)
		}
		// Spot-check key edge cases on CPU
		if cpuOut[0].TriIdx < 0 {
			t.Fatalf("anyHit=%v ray 0 expected hit", anyHit)
		}
		for _, missIdx := range []int{1, 2, 5, 6, 7, 8, 9, 11, 12, 13, 14, 15} {
			if cpuOut[missIdx].TriIdx != -1 {
				t.Fatalf("anyHit=%v ray %d expected miss, got %+v", anyHit, missIdx, cpuOut[missIdx])
			}
		}
		if !anyHit {
			// Negative range [-5, -1] from z=6 along +Z: tri 0 is at t=-4, tri 1 is at t=-2 -> closest is t=-4 (TriIdx=0)
			if cpuOut[3].TriIdx != 0 || !(math.Abs(float64(cpuOut[3].T-(-4))) <= 1e-5) {
				t.Fatalf("negative range hit = %+v, want TriIdx=0 T=-4", cpuOut[3])
			}
			// tMin == tMax == 0 on surface at z=2 -> TriIdx=0, T=0
			if cpuOut[4].TriIdx != 0 || !(math.Abs(float64(cpuOut[4].T)) <= 1e-5) {
				t.Fatalf("t=0 hit = %+v, want TriIdx=0 T=0", cpuOut[4])
			}
			if cpuOut[10].TriIdx != 0 || !(math.Abs(float64(cpuOut[10].T-2)) <= 1e-5) {
				t.Fatalf("[-Inf,+Inf] hit = %+v, want TriIdx=0 T=2", cpuOut[10])
			}
		} else {
			if cpuOut[3].TriIdx < 0 || cpuOut[4].TriIdx < 0 || cpuOut[10].TriIdx < 0 {
				t.Fatalf("anyHit=true expected hits on rays 3, 4, 10: %+v", []Hit{cpuOut[3], cpuOut[4], cpuOut[10]})
			}
		}
	}

	// Verify GPU matches CPU on all edge cases (including nil/empty BVH with hw != nil)
	t.Run("gpu", func(t *testing.T) {
		hw := openTestGPU(t)
		emptyOut := []Hit{{TriIdx: 7}, {TriIdx: 8}}
		if err := emptyBVH.TraceBatch(hw, rays2, nil, nil, false, emptyOut); err != nil {
			t.Fatalf("GPU empty TraceBatch: %v", err)
		}
		if emptyOut[0].TriIdx != -1 || emptyOut[1].TriIdx != -1 {
			t.Fatalf("GPU empty out = %+v, want misses", emptyOut)
		}
		for _, anyHit := range []bool{false, true} {
			cpuOut := make([]Hit, len(edgeRays))
			gpuOut := make([]Hit, len(edgeRays))
			for i := range gpuOut {
				gpuOut[i] = Hit{TriIdx: 77, T: 11}
			}
			if err := bvh.TraceBatch(nil, edgeRays, edgeTMin, edgeTMax, anyHit, cpuOut); err != nil {
				t.Fatal(err)
			}
			if err := bvh.TraceBatch(hw, edgeRays, edgeTMin, edgeTMax, anyHit, gpuOut); err != nil {
				t.Fatalf("GPU TraceBatch(anyHit=%v): %v", anyHit, err)
			}
			assertHitsMatch(t, cpuOut, gpuOut, anyHit)
		}
		// All-inactive GPU chunk exercises the !anyActive fast skip and stale-output overwrite.
		inactiveRays := []Ray{
			{Origin: math3d.Vec3{}, Dir: math3d.Vec3{}},
			{Origin: math3d.Vec3{X: nan}, Dir: math3d.Vec3{Z: 1}},
			{Origin: math3d.Vec3{Z: 0}, Dir: math3d.Vec3{Z: 1}},
		}
		inactiveMin := []float32{0, 0, 5}
		inactiveMax := []float32{10, 10, 1}
		inactiveOut := []Hit{{TriIdx: 3, T: 1}, {TriIdx: 4, T: 2}, {TriIdx: 5, T: 3}}
		if err := bvh.TraceBatch(hw, inactiveRays, inactiveMin, inactiveMax, false, inactiveOut); err != nil {
			t.Fatalf("GPU all-inactive TraceBatch: %v", err)
		}
		for i, h := range inactiveOut {
			if h.TriIdx != -1 || h.T != 0 {
				t.Fatalf("all-inactive out[%d] = %+v, want Hit{TriIdx:-1}", i, h)
			}
		}
	})
}

func makeRandomSoup(seed uint64, triCount int) ([]math3d.Vec3, []uint32) {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	pos := make([]math3d.Vec3, 0, triCount*3)
	idx := make([]uint32, 0, triCount*3)
	for t := range triCount {
		cx := (rng.Float32()*2 - 1) * 8
		cy := (rng.Float32()*2 - 1) * 8
		cz := (rng.Float32()*2 - 1) * 8
		base := uint32(len(pos))
		for range 3 {
			pos = append(pos, math3d.Vec3{
				X: cx + (rng.Float32()*2-1)*1.4,
				Y: cy + (rng.Float32()*2-1)*1.4,
				Z: cz + (rng.Float32()*2-1)*1.4,
			})
		}
		idx = append(idx, base, base+1, base+2)
		_ = t
	}
	return pos, idx
}

func makeRandomRays(seed uint64, n int) ([]Ray, []float32, []float32) {
	rng := rand.New(rand.NewPCG(seed, seed^0xbf58476d1ce4e5b9))
	rays := make([]Ray, n)
	tMin := make([]float32, n)
	tMax := make([]float32, n)
	for i := range n {
		origin := math3d.Vec3{
			X: (rng.Float32()*2 - 1) * 10,
			Y: (rng.Float32()*2 - 1) * 10,
			Z: (rng.Float32()*2 - 1) * 10,
		}
		dir := math3d.Vec3{
			X: rng.Float32()*2 - 1,
			Y: rng.Float32()*2 - 1,
			Z: rng.Float32()*2 - 1,
		}
		if dir.Len() < 1e-4 {
			dir = math3d.Vec3{Z: 1}
		} else {
			dir = dir.Norm()
		}
		rays[i] = Ray{Origin: origin, Dir: dir}
		switch i % 5 {
		case 0:
			tMin[i] = 0
			tMax[i] = float32(math.Inf(1))
		case 1:
			tMin[i] = 0.25
			tMax[i] = 12
		case 2:
			tMin[i] = 2.0
			tMax[i] = 6.0
		case 3:
			tMin[i] = -3.0
			tMax[i] = 8.0
		case 4:
			tMin[i] = 0.01
			tMax[i] = 3.5
		}
	}
	return rays, tMin, tMax
}

func approxEqual32(a, b, tol float64) bool {
	return math.Abs(float64(a-b)) <= tol
}

func approxEqualVec3(a, b math3d.Vec3, tol float64) bool {
	return approxEqual32(float64(a.X), float64(b.X), tol) &&
		approxEqual32(float64(a.Y), float64(b.Y), tol) &&
		approxEqual32(float64(a.Z), float64(b.Z), tol)
}

func assertHitsMatch(t *testing.T, want, got []Hit, anyHit bool) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("len mismatch: want %d, got %d", len(want), len(got))
	}
	const tol = 1e-5
	for i := range want {
		w, g := want[i], got[i]
		if (w.TriIdx >= 0) != (g.TriIdx >= 0) {
			t.Fatalf("ray %d hit/miss mismatch (anyHit=%v): want %+v, got %+v", i, anyHit, w, g)
		}
		if w.TriIdx < 0 {
			continue
		}
		if w.TriIdx != g.TriIdx || w.MatIdx != g.MatIdx {
			t.Fatalf("ray %d TriIdx/MatIdx mismatch (anyHit=%v): want (%d,%d) T=%v, got (%d,%d) T=%v",
				i, anyHit, w.TriIdx, w.MatIdx, w.T, g.TriIdx, g.MatIdx, g.T)
		}
		if !(math.Abs(float64(w.T-g.T)) <= tol) ||
			!(math.Abs(float64(w.U-g.U)) <= tol) ||
			!(math.Abs(float64(w.V-g.V)) <= tol) ||
			!approxEqualVec3(w.Pos, g.Pos, tol) ||
			!approxEqualVec3(w.Normal, g.Normal, tol) ||
			!approxEqualVec3(w.FaceNormal, g.FaceNormal, tol) {
			t.Fatalf("ray %d (TriIdx=%d) attribute mismatch:\nwant %+v\ngot  %+v", i, w.TriIdx, w, g)
		}
	}
}

func TestTraceBatchRandomSoupMatchesIntersectAndOccluded(t *testing.T) {
	pos, idx := makeRandomSoup(4453, 600)
	bvh, err := NewBVH(pos, idx)
	if err != nil {
		t.Fatal(err)
	}
	rays, tMin, tMax := makeRandomRays(445301, 2048)

	// Verify CPU TraceBatch matches BVH.Intersect and BVH.Occluded directly.
	refClosest := make([]Hit, len(rays))
	hitsClosest := 0
	for i, r := range rays {
		if h, ok := bvh.Intersect(r, tMin[i], tMax[i]); ok {
			refClosest[i] = h
			hitsClosest++
		} else {
			refClosest[i] = Hit{TriIdx: -1}
		}
	}
	if hitsClosest == 0 || hitsClosest == len(rays) {
		t.Fatalf("expected mix of hits and misses, got %d/%d", hitsClosest, len(rays))
	}

	cpuClosest := make([]Hit, len(rays))
	if err := bvh.TraceBatch(nil, rays, tMin, tMax, false, cpuClosest); err != nil {
		t.Fatal(err)
	}
	assertHitsMatch(t, refClosest, cpuClosest, false)

	cpuAny := make([]Hit, len(rays))
	if err := bvh.TraceBatch(nil, rays, tMin, tMax, true, cpuAny); err != nil {
		t.Fatal(err)
	}
	for i, r := range rays {
		occ := bvh.Occluded(r, tMin[i], tMax[i])
		if (cpuAny[i].TriIdx >= 0) != occ {
			t.Fatalf("ray %d CPU anyHit=%v, Occluded=%v", i, cpuAny[i].TriIdx >= 0, occ)
		}
	}

	// Verify nil tMin/tMax defaults (0, +Inf)
	cpuDefault := make([]Hit, len(rays))
	if err := bvh.TraceBatch(nil, rays, nil, nil, false, cpuDefault); err != nil {
		t.Fatal(err)
	}
	for i, r := range rays {
		h, ok := bvh.Intersect(r, 0, float32(math.Inf(1)))
		if !ok {
			h = Hit{TriIdx: -1}
		}
		if h.TriIdx != cpuDefault[i].TriIdx {
			t.Fatalf("ray %d nil-bounds mismatch: want %d, got %d", i, h.TriIdx, cpuDefault[i].TriIdx)
		}
	}

	t.Run("gpu", func(t *testing.T) {
		hw := openTestGPU(t)

		gpuClosest := make([]Hit, len(rays))
		if err := bvh.TraceBatch(hw, rays, tMin, tMax, false, gpuClosest); err != nil {
			t.Fatalf("GPU closest-hit: %v", err)
		}
		assertHitsMatch(t, refClosest, gpuClosest, false)

		gpuAny := make([]Hit, len(rays))
		if err := bvh.TraceBatch(hw, rays, tMin, tMax, true, gpuAny); err != nil {
			t.Fatalf("GPU any-hit: %v", err)
		}
		assertHitsMatch(t, cpuAny, gpuAny, true)

		gpuDefault := make([]Hit, len(rays))
		if err := bvh.TraceBatch(hw, rays, nil, nil, false, gpuDefault); err != nil {
			t.Fatalf("GPU nil-bounds: %v", err)
		}
		assertHitsMatch(t, cpuDefault, gpuDefault, false)

		// Odd batch widths (1, 7, 13, 129) exercise non-power-of-two texture dimensions.
		for _, n := range []int{1, 7, 13, 129} {
			gpuSub := make([]Hit, n)
			if err := bvh.TraceBatch(hw, rays[:n], tMin[:n], tMax[:n], false, gpuSub); err != nil {
				t.Fatalf("GPU batch n=%d: %v", n, err)
			}
			assertHitsMatch(t, refClosest[:n], gpuSub, false)
		}
	})
}

func TestTraceBatchMultiChunkTiling(t *testing.T) {
	hw := openTestGPU(t)
	pos, idx := makeRandomSoup(445302, 250)
	bvh, err := NewBVH(pos, idx)
	if err != nil {
		t.Fatal(err)
	}

	// Forced small tiles: 8x8 = 64 rays per chunk across 275 rays (5 chunks, partial last tile).
	rays, tMin, tMax := makeRandomRays(445303, 275)
	for _, anyHit := range []bool{false, true} {
		cpuOut := make([]Hit, len(rays))
		gpuOut := make([]Hit, len(rays))
		if err := bvh.TraceBatch(nil, rays, tMin, tMax, anyHit, cpuOut); err != nil {
			t.Fatal(err)
		}
		if err := bvh.traceBatchGPUWithMaxDim(hw, rays, tMin, tMax, anyHit, gpuOut, 8, 8); err != nil {
			t.Fatalf("tiled GPU TraceBatch(anyHit=%v): %v", anyHit, err)
		}
		assertHitsMatch(t, cpuOut, gpuOut, anyHit)
	}

	// Odd-width multi-row tiling (7x5 = 35 rays/chunk across 50 rays) exercises non-256-aligned row readback.
	oddRays, oddMin, oddMax := makeRandomRays(445307, 50)
	for _, anyHit := range []bool{false, true} {
		cpuOdd := make([]Hit, len(oddRays))
		gpuOdd := make([]Hit, len(oddRays))
		if err := bvh.TraceBatch(nil, oddRays, oddMin, oddMax, anyHit, cpuOdd); err != nil {
			t.Fatal(err)
		}
		if err := bvh.traceBatchGPUWithMaxDim(hw, oddRays, oddMin, oddMax, anyHit, gpuOdd, 7, 5); err != nil {
			t.Fatalf("odd-width tiled GPU TraceBatch(anyHit=%v): %v", anyHit, err)
		}
		assertHitsMatch(t, cpuOdd, gpuOdd, anyHit)
	}

	// Larger batch (5,000 rays) spanning multiple rows in default tile configuration.
	bigRays, bigMin, bigMax := makeRandomRays(445304, 5000)
	cpuBig := make([]Hit, len(bigRays))
	gpuBig := make([]Hit, len(bigRays))
	if err := bvh.TraceBatch(nil, bigRays, bigMin, bigMax, false, cpuBig); err != nil {
		t.Fatal(err)
	}
	if err := bvh.TraceBatch(hw, bigRays, bigMin, bigMax, false, gpuBig); err != nil {
		t.Fatalf("large GPU TraceBatch: %v", err)
	}
	assertHitsMatch(t, cpuBig, gpuBig, false)
}

func TestTraceBatchSceneBVHFlagsAndAlpha(t *testing.T) {
	hw := openTestGPU(t)
	// Build a scene BVH exercising:
	// - cutout in front (Z=2.5) so GPU->CPU alpha pass-through retry runs on BOTH anyHit=false and anyHit=true
	// - effect quad (Z=2.2) tested with seeThroughEffects=false and seeThroughEffects=true
	// - noShadow quad (Z=2.0), shadowOnly quad (Z=1.0), opaque receiver (Z=0.0)
	// - single-sided quad (Z=3.0, X centered at 3.5) tested from front and back
	receiver := StaticMesh{Object: "receiver", Mesh: cameraQuad(5), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: true}}
	shadowOnly := StaticMesh{Object: "shadowOnly", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{DoubleSided: true, shadow: render3d.ShadowOnly}}
	noShadow := StaticMesh{Object: "noShadow", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 2}), Material: Material{DoubleSided: true, shadow: render3d.ShadowOff}}
	effectMesh := StaticMesh{Object: "effect", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: 2.2}), Material: Material{DoubleSided: true, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendAdd}}
	cutout := StaticMesh{Object: "cutout", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 2.5}), Material: Material{DoubleSided: true, AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1}}
	oneSided := StaticMesh{Object: "oneSided", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: 7, Z: 3}), Material: Material{DoubleSided: false}}
	scene := &Scene{Meshes: []StaticMesh{receiver, shadowOnly, noShadow, effectMesh, cutout, oneSided}}

	buildSceneBVH := func(seeThroughEffects bool) *BVH {
		var tris []bvhTriangle
		mats := make([]Material, len(scene.Meshes))
		for i, sm := range scene.Meshes {
			mats[i] = sm.Material
			world := sm.World
			if world == (math3d.Mat4{}) {
				world = math3d.Mat4Identity()
			}
			forEachWorldTriangle(sm.Mesh, world, false, func(_ int, _ [3]uint32, tri bvhTriangle) {
				tri.matIdx = i
				tri.doubleSided = sm.Material.DoubleSided
				tri.alphaTested = sm.Material.AlphaMode == render3d.AlphaMask
				tri.effect = sm.Material.isEffect()
				tri.noShadow = sm.Material.shadow == render3d.ShadowOff
				tri.shadowOnly = sm.Material.shadow == render3d.ShadowOnly
				tri.origIdx = len(tris)
				tris = append(tris, tri)
			})
		}
		bvh := buildBVH(tris)
		bvh.seeThroughEffects = seeThroughEffects
		sm := &surfaceMaps{maps: make([]*cameraMaps, len(mats)), anyMaps: true, anyAlpha: true}
		for i, m := range mats {
			if m.AlphaMode == render3d.AlphaMask {
				sm.maps[i] = &cameraMaps{hasAlpha: true, alphaMode: m.AlphaMode, alphaCutoff: m.AlphaCutoff, alpha: m.Alpha}
			}
		}
		sm.attach(bvh)
		if bvh.alpha == nil {
			t.Fatal("expected alpha tester attached to scene BVH")
		}
		return bvh
	}

	rays := []Ray{
		{Origin: math3d.Vec3{Z: 4}, Dir: math3d.Vec3{Z: -1}},               // passes cutout(2.5), hits effect(2.2) or noShadow(2.0) / shadowOnly(1.0)
		{Origin: math3d.Vec3{X: 1.2, Y: 0, Z: 4}, Dir: math3d.Vec3{Z: -1}}, // outside effect(2), passes cutout(2.5), hits noShadow(2.0) / shadowOnly(1.0)
		{Origin: math3d.Vec3{X: 3.5, Y: 0, Z: 4}, Dir: math3d.Vec3{Z: -1}}, // hits receiver(0) only
		{Origin: math3d.Vec3{X: 7, Y: 0, Z: 4}, Dir: math3d.Vec3{Z: -1}},   // front of single-sided quad (Z=3) -> hit
		{Origin: math3d.Vec3{X: 7, Y: 0, Z: 2}, Dir: math3d.Vec3{Z: 1}},    // back of single-sided quad (Z=3) -> miss
		{Origin: math3d.Vec3{X: 10, Y: 10, Z: 4}, Dir: math3d.Vec3{Z: -1}}, // miss
	}
	for _, seeThrough := range []bool{false, true} {
		bvh := buildSceneBVH(seeThrough)
		for _, anyHit := range []bool{false, true} {
			cpuOut := make([]Hit, len(rays))
			gpuOut := make([]Hit, len(rays))
			if err := bvh.TraceBatch(nil, rays, nil, nil, anyHit, cpuOut); err != nil {
				t.Fatal(err)
			}
			if err := bvh.TraceBatch(hw, rays, nil, nil, anyHit, gpuOut); err != nil {
				t.Fatalf("scene BVH GPU TraceBatch(seeThrough=%v, anyHit=%v): %v", seeThrough, anyHit, err)
			}
			assertHitsMatch(t, cpuOut, gpuOut, anyHit)
			// Verify expected material hits on key rays:
			// Ray 1 hits cutout(4) first on GPU and must retry to noShadow(2) on closest-hit or shadowOnly(1) on any-hit.
			if !anyHit {
				if cpuOut[1].MatIdx != 2 {
					t.Fatalf("seeThrough=%v closest ray 1 MatIdx=%d, want 2 (noShadow behind transparent cutout)", seeThrough, cpuOut[1].MatIdx)
				}
				wantRay0Mat := 3 // effect
				if seeThrough {
					wantRay0Mat = 2 // noShadow
				}
				if cpuOut[0].MatIdx != wantRay0Mat {
					t.Fatalf("seeThrough=%v closest ray 0 MatIdx=%d, want %d", seeThrough, cpuOut[0].MatIdx, wantRay0Mat)
				}
			} else {
				if cpuOut[1].MatIdx != 0 && cpuOut[1].MatIdx != 1 {
					t.Fatalf("seeThrough=%v anyHit ray 1 MatIdx=%d, want 0 or 1 (behind cutout and noShadow)", seeThrough, cpuOut[1].MatIdx)
				}
			}
			// Ray 3 (front of single-sided) hits mat 5; ray 4 (back of single-sided) misses.
			if cpuOut[3].MatIdx != 5 || cpuOut[4].TriIdx != -1 {
				t.Fatalf("seeThrough=%v anyHit=%v single-sided rays = (%+v, %+v)", seeThrough, anyHit, cpuOut[3], cpuOut[4])
			}
		}
	}
}

func TestTraceBatchConcurrentCPU(t *testing.T) {
	pos, idx := makeRandomSoup(445305, 120)
	bvh, err := NewBVH(pos, idx)
	if err != nil {
		t.Fatal(err)
	}
	rays, tMin, tMax := makeRandomRays(445306, 256)
	ref := make([]Hit, len(rays))
	if err := bvh.TraceBatch(nil, rays, tMin, tMax, false, ref); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := make([]Hit, len(rays))
			if err := bvh.TraceBatch(nil, rays, tMin, tMax, false, out); err != nil {
				t.Errorf("concurrent TraceBatch: %v", err)
				return
			}
			for i := range ref {
				if out[i].TriIdx != ref[i].TriIdx {
					t.Errorf("ray %d mismatch: want %d, got %d", i, ref[i].TriIdx, out[i].TriIdx)
					return
				}
			}
		}()
	}
	wg.Wait()
}
