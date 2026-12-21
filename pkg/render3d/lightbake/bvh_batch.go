package lightbake

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	batchTraceMaxTileDim    = 1024
	batchTraceMaxTileHeight = 256
)

// batchTraceWGSL shares tracePrelude and traverseRange with RenderCamera's hardware path.
// rays[0] carries (width, count, anyHitFlag, 0); each ray occupies two vec4s starting at rays[1].
const batchTraceWGSL = tracePrelude + `
@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
 let header = rays[0];
 let rayIdx = u32(p.y)*u32(header.x) + u32(p.x);
 if (rayIdx >= u32(header.y)) { return vec4<f32>(0.0, 0.0, 0.0, 1.0); }
 let base = 1u + rayIdx*2u;
 let ray = rays[base];
 let dirMax = rays[base+1u];
 let anyHit = header.z > 0.5;
 let hit = traverseRange(ray.xyz, ray.w, dirMax.xyz, dirMax.w, anyHit, anyHit, false);
 let id = u32(hit.x + 1.0);
 return vec4<f32>(f32(id & 255u), f32((id >> 8u) & 255u), f32((id >> 16u) & 255u), 255.0)/255.0;
}
`

// TraceBatch traces rays against b, writing one [Hit] per ray into out[:len(rays)].
// Misses are recorded as Hit{TriIdx: -1}.
//
// tMin and tMax supply per-ray distance bounds; when tMin is nil every ray uses 0,
// and when tMax is nil every ray uses +Inf. When anyHit is false, TraceBatch finds
// the closest intersection matching [BVH.Intersect]; when anyHit is true, it stops
// at the first occluding hit matching [BVH.Occluded].
//
// When hw is non-nil, traversal runs in tiled GPU passes over the shared threaded
// BVH representation and reconstructs exact float32 hit attributes on the host;
// when hw is nil, TraceBatch runs the equivalent CPU traversal.
func (b *BVH) TraceBatch(hw *gpu.HardwareRenderer, rays []Ray, tMin, tMax []float32, anyHit bool, out []Hit) error {
	if len(out) < len(rays) {
		return fmt.Errorf("lightbake: TraceBatch output length %d is smaller than ray count %d", len(out), len(rays))
	}
	if tMin != nil && len(tMin) != len(rays) {
		return fmt.Errorf("lightbake: TraceBatch tMin length %d does not match ray count %d", len(tMin), len(rays))
	}
	if tMax != nil && len(tMax) != len(rays) {
		return fmt.Errorf("lightbake: TraceBatch tMax length %d does not match ray count %d", len(tMax), len(rays))
	}
	if len(rays) == 0 {
		return nil
	}
	if b == nil || len(b.nodes) == 0 {
		for i := range rays {
			out[i] = Hit{TriIdx: -1}
		}
		return nil
	}
	if hw == nil {
		b.traceBatchCPU(rays, tMin, tMax, anyHit, out)
		return nil
	}
	return b.traceBatchGPUWithMaxDim(hw, rays, tMin, tMax, anyHit, out, batchTraceMaxTileDim, batchTraceMaxTileHeight)
}

func rayBounds(i int, tMin, tMax []float32) (float32, float32) {
	rMin := float32(0)
	if tMin != nil {
		rMin = tMin[i]
	}
	rMax := float32(math.Inf(1))
	if tMax != nil {
		rMax = tMax[i]
	}
	return rMin, rMax
}

func (b *BVH) traceOneCPU(r Ray, rMin, rMax float32, anyHit bool) Hit {
	if !(rMin <= rMax) || r.Dir == (math3d.Vec3{}) {
		return Hit{TriIdx: -1}
	}
	if anyHit {
		if h, ok := b.intersectAny(r, rMin, rMax); ok {
			return h
		}
		return Hit{TriIdx: -1}
	}
	if h, ok := b.Intersect(r, rMin, rMax); ok {
		return h
	}
	return Hit{TriIdx: -1}
}

func (b *BVH) traceBatchCPU(rays []Ray, tMin, tMax []float32, anyHit bool, out []Hit) {
	for i, r := range rays {
		rMin, rMax := rayBounds(i, tMin, tMax)
		out[i] = b.traceOneCPU(r, rMin, rMax, anyHit)
	}
}

func minPositiveUint64(a, b uint64) uint64 {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

func (b *BVH) traceBatchGPUWithMaxDim(hw *gpu.HardwareRenderer, rays []Ray, tMin, tMax []float32, anyHit bool, out []Hit, maxW, maxH int) error {
	dev := hw.Device()
	if dev == nil {
		return fmt.Errorf("lightbake: GPU traversal requires a hardware device")
	}
	if !dev.Features().StorageBuffers {
		return fmt.Errorf("lightbake: GPU traversal needs storage buffers")
	}
	mod, err := gpu.CompileWGSL(batchTraceWGSL)
	if err != nil {
		return err
	}
	tree, err := b.gpuTree(false)
	if err != nil {
		return err
	}
	limits := dev.Limits()
	maxStorage := minPositiveUint64(limits.MaxStorageBufferBindingSize, limits.MaxBufferSize)
	if maxStorage > 0 && uint64(len(tree)) > maxStorage {
		return fmt.Errorf("lightbake: GPU tree size %d exceeds device storage buffer limit %d", len(tree), maxStorage)
	}

	if lim := int(limits.MaxTextureDimension2D); lim > 0 {
		if lim < maxW {
			maxW = lim
		}
		if lim < maxH {
			maxH = lim
		}
	}
	if maxW < 1 || maxH < 1 {
		return fmt.Errorf("lightbake: device texture dimension limit %dx%d too small for GPU ray batch", maxW, maxH)
	}
	maxRays := maxW * maxH
	if maxStorage > 0 {
		if maxStorage < 48 {
			return fmt.Errorf("lightbake: device storage buffer limit %d too small for GPU ray batch", maxStorage)
		}
		if byBuf := int((maxStorage - 16) / 32); byBuf < maxRays {
			maxRays = byBuf
		}
	}
	if maxRays < 1 {
		return fmt.Errorf("lightbake: device limits do not permit GPU ray batch")
	}

	chunkCap := min(len(rays), maxRays)
	width := min(chunkCap, maxW)
	height := min((chunkCap+width-1)/width, maxH)
	chunkCap = min(chunkCap, width*height)

	geom, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(len(tree)), Usage: gpu.UsageStorage, Data: tree})
	if err != nil {
		return err
	}
	defer geom.Close()

	input := make([]byte, 16+chunkCap*32)
	rayBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(len(input)), Usage: gpu.UsageStorage | gpu.UsageCopyDst})
	if err != nil {
		return err
	}
	defer rayBuf.Close()

	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  uint32(width),
		Height: uint32(height),
		Format: gpu.FormatRGBA8Unorm,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		return err
	}
	defer tex.Close()

	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
	})
	if err != nil {
		return err
	}
	defer layout.Close()

	group, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: geom},
		{Binding: 1, Buffer: rayBuf},
	})
	if err != nil {
		return err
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
		return err
	}
	defer pipe.Close()

	anyFlag := float32(0)
	if anyHit {
		anyFlag = 1
	}
	expectedBytes := width * height * 4
	skipGPU := make([]bool, chunkCap)

	for offset := 0; offset < len(rays); offset += chunkCap {
		chunkLen := min(chunkCap, len(rays)-offset)
		binary.LittleEndian.PutUint32(input[0:], math.Float32bits(float32(width)))
		binary.LittleEndian.PutUint32(input[4:], math.Float32bits(float32(chunkLen)))
		binary.LittleEndian.PutUint32(input[8:], math.Float32bits(anyFlag))
		binary.LittleEndian.PutUint32(input[12:], 0)

		anyActive := false
		for i := range chunkLen {
			idx := offset + i
			r := rays[idx]
			rMin, rMax := rayBounds(idx, tMin, tMax)
			base := 16 + i*32

			if !(rMin <= rMax) || math.IsInf(float64(rMin), 1) || math.IsInf(float64(rMax), -1) || r.Dir == (math3d.Vec3{}) {
				skipGPU[i] = true
				out[idx] = Hit{TriIdx: -1}
				packInactiveRay(input[base:])
				continue
			}
			if !isFiniteVec3(r.Origin) || !isFiniteVec3(r.Dir) {
				skipGPU[i] = true
				out[idx] = b.traceOneCPU(r, rMin, rMax, anyHit)
				packInactiveRay(input[base:])
				continue
			}
			skipGPU[i] = false
			anyActive = true
			gpuMin := max(rMin, -math.MaxFloat32)
			gpuMax := min(rMax, math.MaxFloat32)
			for j, f := range [...]float32{r.Origin.X, r.Origin.Y, r.Origin.Z, gpuMin, r.Dir.X, r.Dir.Y, r.Dir.Z, gpuMax} {
				binary.LittleEndian.PutUint32(input[base+j*4:], math.Float32bits(f))
			}
		}
		if !anyActive {
			continue
		}

		dev.WriteBuffer(rayBuf, 0, input[:16+chunkLen*32])
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: tex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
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
			return err
		}
		if readErr != nil {
			return readErr
		}
		if len(pixels) != expectedBytes {
			return fmt.Errorf("lightbake: GPU hit buffer size %d, expected %d", len(pixels), expectedBytes)
		}

		for i := range chunkLen {
			if skipGPU[i] {
				continue
			}
			idx := offset + i
			id := int(binary.LittleEndian.Uint32(pixels[i*4:])&0xffffff) - 1
			if id < 0 {
				out[idx] = Hit{TriIdx: -1}
				continue
			}
			if id >= len(b.leafTris) {
				return fmt.Errorf("lightbake: invalid GPU triangle index %d", id)
			}
			r := rays[idx]
			rMin, rMax := rayBounds(idx, tMin, tMax)
			t := &b.leafTris[id]
			d, u, v, valid := intersectTriangle(t, r, rMin, rMax)
			if !valid || (t.alphaTested && b.alpha != nil && b.alpha.passes(t, r, u, v)) {
				out[idx] = b.traceOneCPU(r, rMin, rMax, anyHit)
			} else {
				out[idx] = t.surfaceHit(r, d, u, v)
			}
		}
	}
	return nil
}

// packInactiveRay writes a degenerate [1, 0] range so traverseRange exits on the root node without reading non-finite values.
func packInactiveRay(dst []byte) {
	for j, f := range [...]float32{0, 0, 0, 1, 0, 0, 0, 0} {
		binary.LittleEndian.PutUint32(dst[j*4:], math.Float32bits(f))
	}
}
