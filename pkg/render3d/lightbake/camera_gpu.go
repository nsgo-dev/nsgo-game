package lightbake

import (
	"encoding/binary"
	"fmt"
	"iter"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

type rayKind uint8

const (
	pathRay rayKind = iota
	visibilityRay
	emitterRay
)

type rayQuery func(Ray, float32, float32, rayKind) (Hit, bool)

func (q rayQuery) occluded(b *BVH, r Ray, minT, maxT float32) bool {
	if q == nil {
		return b.Occluded(r, minT, maxT)
	}
	_, blocked := q(r, minT, min(maxT, math.MaxFloat32), visibilityRay)
	return blocked
}

// Traverse threaded nodes in preorder. A miss jumps past the whole subtree. The leaf records follow their bounds inline.
func (b *BVH) gpuTree() ([]byte, error) {
	if len(b.leafTris) > 1<<24 || 2*len(b.nodes)+3*len(b.leafTris) > 1<<24 {
		return nil, fmt.Errorf("lightbake: GPU tree exceeds exact float indices")
	}
	buf := make([]byte, 16, 16*(1+2*len(b.nodes)+3*len(b.leafTris)))
	append4 := func(v math3d.Vec3, w float32) {
		for _, f := range [...]float32{v.X, v.Y, v.Z, w} {
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(f))
		}
	}
	var visit func(int)
	visit = func(i int) {
		n := b.nodes[i]
		start := len(buf)
		append4(n.bounds.Min, 0)
		append4(n.bounds.Max, float32(n.triCount))
		if n.triCount == 0 {
			visit(int(n.leftFirst))
			visit(int(n.leftFirst) + 1)
		} else {
			for j := n.leftFirst; j < n.leftFirst+n.triCount; j++ {
				t := &b.leafTris[j]
				flag := float32(1)
				if t.doubleSided {
					flag = 2
				}
				caster := flag
				if t.noShadow || t.effect {
					caster = 0
				}
				if t.shadowOnly || (t.effect && b.seeThroughEffects) {
					flag = 0
				}
				append4(t.v0, float32(j))
				append4(t.e1, flag)
				append4(t.e2, caster)
			}
		}
		binary.LittleEndian.PutUint32(buf[start+12:], math.Float32bits(float32(len(buf)/16)))
	}
	if len(b.nodes) > 0 {
		visit(0)
	}
	binary.LittleEndian.PutUint32(buf, math.Float32bits(float32(len(buf)/16)))
	return buf, nil
}

// A fragment invocation owns one ray. This also works on backends exposing storage buffers without compute passes.
const traceWGSL = `
@group(0) @binding(0) var<storage, read> tree: array<vec4<f32>>;
@group(0) @binding(1) var<storage, read> rays: array<vec4<f32>>;

@vertex
fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
 return vec4<f32>(f32((i << 1u) & 2u)*2.0-1.0, f32(i & 2u)*2.0-1.0,0.0,1.0);
}

@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
 let idx = (u32(p.y)*128u + u32(p.x))*2u;
 let ray = rays[idx];
 let dir = rays[idx+1u].xyz;
 // A zero limit selects camera geometry. Positive limits are bounded any-hit queries. Negative limits request the nearest shadow caster for emitter sampling.
 let limit = rays[idx+1u].w;
 var hit = vec4<f32>(-1.0, select(abs(limit), 1e30, limit == 0.0), 0.0, 0.0);
 if (ray.w < 0.0) { return vec4<f32>(0.0,0.0,0.0,1.0); }
 let inv = select(vec3<f32>(1e30),vec3<f32>(1.0)/dir,abs(dir)>vec3<f32>(1e-30));
 var i = 1u;
 let end = u32(tree[0].x);
 loop {
  if(i >= end){break;}
  let lo = tree[i];
  let hi = tree[i+1u];
  let a = (lo.xyz-ray.xyz)*inv;
  let b = (hi.xyz-ray.xyz)*inv;
  let mn = min(a,b);
  let mx = max(a,b);
  if(max(max(mn.x,mn.y),max(mn.z,ray.w))>min(min(mx.x,mx.y),min(mx.z,hit.y))){
   i=u32(lo.w);
  }else{
   i=i+2u;
   let stop = i+u32(hi.w)*3u;
   loop {
    if(i>=stop){break;}
    let v0=tree[i];
    let e1=tree[i+1u];
    let e2=tree[i+2u].xyz;
    let flag=select(e1.w,tree[i+2u].w,limit!=0.0);
    i=i+3u;
    let pv=cross(dir,e2);
    let det=dot(e1.xyz,pv);
    if(flag>0.0 && (det>=1e-8 || (flag==2.0 && det<= -1e-8))){
     let tv=ray.xyz-v0.xyz;
     let u=dot(tv,pv)/det;
     let q=cross(tv,e1.xyz);
     let v=dot(dir,q)/det;
     let d=dot(e2,q)/det;
     if(u>=0.0 && v>=0.0 && u+v<=1.0 && d>=ray.w && d<=hit.y){
      hit=vec4<f32>(v0.w,d,u,v);
      if(limit>0.0){i=end; break;}
     }
    }
   }
  }
 }
 let id=u32(hit.x+1.0);
 return vec4<f32>(f32(id & 255u), f32((id >> 8u) & 255u), f32((id >> 16u) & 255u),255.0)/255.0;
}
`

// Suspend each pixel at its next ray query. The renderer stays on the calling goroutine, and every pixel consumes its own original random stream.
type pathLane struct {
	next       func() (Ray, bool)
	stop       func()
	minT, maxT float32
	kind       rayKind
	ray        Ray
	hit        Hit
	ok         bool
}

func (rt *rayTracer) renderHardware(out *CameraImage, inv math3d.Mat4, opts CameraRenderOptions, lens *cameraLens) error {
	hw := opts.Hardware
	dev := hw.Device()
	if !dev.Features().StorageBuffers {
		return fmt.Errorf("lightbake: GPU traversal needs storage buffers")
	}
	mod, err := gpu.CompileWGSL(traceWGSL)
	if err != nil {
		return err
	}
	tree, err := rt.bvh.gpuTree()
	if err != nil {
		return err
	}
	geom, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(len(tree)), Usage: gpu.UsageStorage, Data: tree})
	if err != nil {
		return err
	}
	defer geom.Close()
	const width = 128
	height := min(32, (len(out.Pix)+width-1)/width)
	batch := height * width
	input := make([]byte, batch*32)
	rays, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(len(input)), Usage: gpu.UsageStorage | gpu.UsageCopyDst})
	if err != nil {
		return err
	}
	defer rays.Close()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{Width: width, Height: uint32(height), Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc})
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
	group, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{{Binding: 0, Buffer: geom}, {Binding: 1, Buffer: rays}})
	if err != nil {
		return err
	}
	defer group.Close()
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex: gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"}, Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts: []*gpu.BindGroupLayout{layout}, Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets: []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}}, SampleCount: 1})
	if err != nil {
		return err
	}
	defer pipe.Close()
	lanes := make([]pathLane, batch)
	defer func() {
		for i := range lanes {
			if lanes[i].stop != nil {
				lanes[i].stop()
			}
		}
	}()
	nextPixel := 0
	// Reuse each coroutine across pixels so additional visibility queries need no new stacks.
	for i := range lanes {
		if i >= len(out.Pix) {
			binary.LittleEndian.PutUint32(input[i*32+12:], math.Float32bits(-1))
			continue
		}
		lane := &lanes[i]
		lane.next, lane.stop = iter.Pull(func(yield func(Ray) bool) {
			stopped := false
			trace := func(r Ray, minT, maxT float32, kind rayKind) (Hit, bool) {
				lane.minT, lane.maxT, lane.kind = minT, maxT, kind
				if stopped || !yield(r) {
					stopped = true
					return Hit{}, false
				}
				return lane.hit, lane.ok
			}
			for !stopped && nextPixel < len(out.Pix) {
				pixel := nextPixel
				nextPixel++
				out.Pix[pixel] = rt.renderPixel(inv, pixel%out.Width, pixel/out.Width, opts, lens, trace)
			}
		})
	}
	for {
		active := false
		for i := range lanes {
			lane := &lanes[i]
			if lane.next == nil {
				continue
			}
			ray, ok := lane.next()
			if !ok {
				lane.next = nil
				binary.LittleEndian.PutUint32(input[i*32+12:], math.Float32bits(-1))
				continue
			}
			active = true
			lane.ray = ray
			var limit float32
			switch lane.kind {
			case visibilityRay:
				limit = lane.maxT
			case emitterRay:
				limit = -lane.maxT
			}
			for j, f := range [...]float32{ray.Origin.X, ray.Origin.Y, ray.Origin.Z, lane.minT, ray.Dir.X, ray.Dir.Y, ray.Dir.Z, limit} {
				binary.LittleEndian.PutUint32(input[i*32+j*4:], math.Float32bits(f))
			}
		}
		if !active {
			return nil
		}
		dev.WriteBuffer(rays, 0, input)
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
			return err
		}
		if readErr != nil {
			return readErr
		}
		if len(pixels) != batch*4 {
			return fmt.Errorf("lightbake: GPU hit buffer size %d, expected %d", len(pixels), batch*4)
		}
		for i := range lanes {
			lane := &lanes[i]
			if lane.next == nil {
				continue
			}
			p := pixels[i*4:]
			id := int(binary.LittleEndian.Uint32(p)&0xffffff) - 1
			lane.ok = id >= 0
			if !lane.ok {
				continue
			}
			if id >= len(rt.bvh.leafTris) {
				return fmt.Errorf("lightbake: invalid GPU triangle index %d", id)
			}
			r := lane.ray
			t := &rt.bvh.leafTris[id]
			// Reconstruct barycentrics from the selected triangle without quantizing distances or UVs in the 8-bit target.
			d, u, v, valid := intersectTriangle(t, r, lane.minT, lane.maxT)
			if !valid || t.alphaTested && rt.bvh.alpha != nil && rt.bvh.alpha.passes(t, r, u, v) {
				switch lane.kind {
				case visibilityRay:
					lane.ok = rt.bvh.Occluded(r, lane.minT, lane.maxT)
				case emitterRay:
					lane.hit, lane.ok = rt.bvh.intersectShadow(r, lane.minT, lane.maxT)
				default:
					lane.hit, lane.ok = rt.bvh.Intersect(r, lane.minT, lane.maxT)
				}
			} else if lane.kind != visibilityRay {
				lane.hit = t.surfaceHit(r, d, u, v)
			}
		}
	}
}
