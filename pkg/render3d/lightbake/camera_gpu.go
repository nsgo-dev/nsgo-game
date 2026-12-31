package lightbake

import (
	"encoding/binary"
	"fmt"
	"iter"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

type rayKind uint8

const (
	pathRay rayKind = iota
	visibilityRay
	emitterRay
	lightingRay
)

type rayQuery struct {
	trace func(Ray, float32, float32, rayKind) (Hit, bool)
	batch *directBatch
	// alpha enforces TransparentBounces, nil when it is unlimited.
	alpha *alphaBudget
	// view applies the objects' ray flags, nil when none is set.
	view *cameraView
}

func (q *rayQuery) occluded(b *BVH, r Ray, minT, maxT float32) bool {
	if q == nil {
		return b.Occluded(r, minT, maxT)
	}
	_, blocked := q.trace(r, minT, min(maxT, math.MaxFloat32), visibilityRay)
	return blocked
}

// Traverse threaded nodes in preorder. A miss jumps past the whole subtree. The leaf records follow their bounds inline.
func (b *BVH) gpuTree(shade bool) ([]byte, error) {
	if len(b.leafTris) >= 1<<24 || 1+2*len(b.nodes)+3*len(b.leafTris) > 1<<24 {
		return nil, fmt.Errorf("lightbake: GPU tree exceeds exact float indices")
	}
	buf := make([]byte, 16, 16*(1+2*len(b.nodes)+3*len(b.leafTris)))
	append4 := func(v math3d.Vec3, w float32) {
		for _, f := range [...]float32{v.X, v.Y, v.Z, w} {
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(f))
		}
	}
	var masks gpuMasks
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
				} else if shade && t.alphaTested && b.alpha != nil {
					caster += float32(4 * masks.record(b.alpha, t))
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
	return append(buf, masks.data...), nil
}

// A fragment invocation owns one ray. This also works on backends exposing storage buffers without compute passes.
const tracePrelude = `
@group(0) @binding(0) var<storage, read> tree: array<vec4<f32>>;
@group(0) @binding(1) var<storage, read> rays: array<vec4<f32>>;

@vertex
fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
 return vec4<f32>(f32((i << 1u) & 2u)*2.0-1.0, f32(i & 2u)*2.0-1.0,0.0,1.0);
}

` + maskWGSL + `
// One select per component: nsgo lowers a vector select with a vector condition to mix, which cancels 1e30 to 0 on AMD GPUs and gives NaN where dir is 0 on Apple ones (https://github.com/nsgo-dev/nsgo/issues/5629).
fn rayInverse(dir:vec3<f32>)->vec3<f32>{
 return vec3<f32>(select(1e30,1.0/dir.x,abs(dir.x)>1e-30),select(1e30,1.0/dir.y,abs(dir.y)>1e-30),select(1e30,1.0/dir.z,abs(dir.z)>1e-30));
}

fn traverseRange(origin:vec3<f32>,tMin:f32,dir:vec3<f32>,tMax:f32,shadow:bool,anyHit:bool,masks:bool)->vec4<f32>{
 var hit = vec4<f32>(-1.0, tMax, 0.0, 0.0);

 let inv = rayInverse(dir);
 var i = 1u;
 let end = u32(tree[0].x);
 loop {
  if(i >= end){break;}
  let lo = tree[i];
  let hi = tree[i+1u];
  let a = (lo.xyz-origin)*inv;
  let b = (hi.xyz-origin)*inv;
  let mn = min(a,b);
  let mx = max(a,b);
  if(max(max(mn.x,mn.y),max(mn.z,tMin))>min(min(mx.x,mx.y),min(mx.z,hit.y))){
   i=u32(lo.w);
  }else{
   i=i+2u;
   let stop = i+u32(hi.w)*3u;
   loop {
    if(i>=stop){break;}
    let v0=tree[i];
    let e1=tree[i+1u];
    let e2=tree[i+2u].xyz;
    let tag=u32(tree[i+2u].w);
    let flag=select(e1.w,f32(tag&3u),shadow);
    i=i+3u;
    let pv=cross(dir,e2);
    let det=dot(e1.xyz,pv);
    let edges=abs(e1.xyz);
    let sides=abs(e2);
    let least=min(1e-8,1e-6*max(edges.x,max(edges.y,edges.z))*max(sides.x,max(sides.y,sides.z)));
    if(flag>0.0 && (det>=least || (flag==2.0 && det<= -least))){
     let tv=origin-v0.xyz;
     let u=dot(tv,pv)/det;
     let q=cross(tv,e1.xyz);
     let v=dot(dir,q)/det;
     let d=dot(e2,q)/det;
     if(u>=0.0 && v>=0.0 && u+v<=1.0 && d>=tMin && d<=hit.y){
      // Setting i ends both loops at their own checks. Metal's compiler for AMD GPUs loses hits, or hangs, on a break, continue or return nested in here (see https://github.com/nsgo-dev/nsgo/issues/5650).
      var state=1u;
      if(masks && tag>=4u){state=maskVisibility(tag>>2u,u,v,origin,dir);}
      if(state==2u){
       hit=vec4<f32>(-2.0);
       i=end;
      }else if(state!=0u){
       hit=vec4<f32>(v0.w,d,u,v);
       if(anyHit){i=end;}
      }
     }
    }
   }
  }
 }
 return hit;
}

// A zero limit selects camera geometry, positive limits select any shadow caster and negative limits the nearest caster.
fn traverse(ray:vec4<f32>,dir:vec3<f32>,limit:f32,masks:bool)->vec4<f32>{
 return traverseRange(ray.xyz,ray.w,dir,select(abs(limit),1e30,limit==0.0),limit!=0.0,limit>0.0,masks);
}
`

const traceWGSL = tracePrelude + `
@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
 let idx = (u32(p.y)*128u + u32(p.x))*2u;
 let ray = rays[idx];
 if (ray.w < 0.0) { return vec4<f32>(0.0,0.0,0.0,1.0); }
 let r=rays[idx+1u];
 let hit=traverse(ray,r.xyz,r.w,false);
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
	lighting   directBatch
	hit        Hit
	ok         bool
}

func (rt *rayTracer) renderHardware(out *CameraImage, inv math3d.Mat4, opts CameraRenderOptions, lens *cameraLens) error {
	hw := opts.Hardware
	dev := hw.Device()
	if !dev.Features().StorageBuffers {
		return fmt.Errorf("lightbake: GPU traversal needs storage buffers")
	}
	// The shader neither counts alpha pass-throughs nor evaluates a surface without its glossy lobes, so those settings are lit on the host too.
	hostLit := (opts.TransparentBounces > 0 && rt.bvh.alpha != nil) || (rt.paths != nil && rt.paths.noReflective)
	// Bound the worst-case storage per pass. Fall back to CPU direct lighting when transmissive shadow rays or random-walk subsurface scattering are active on a matching scene, a material scales its specular reflection, or a light's shadow mask leaves out a mesh, which the shader's traversal cannot.
	shade := !hostLit && opts.HardwareShading && opts.HardwareShadows && !(rt.transmissiveShadows && rt.hasTransmissive) && !(rt.randomWalkSubsurface != nil && rt.hasRandomWalkSubsurface) && !rt.hasSpecular() && !rt.hasShaderGraph() && !rt.links.masksShadows() && len(rt.lights) > 0 && len(rt.lights) <= 32 && dev.SupportsFormat(gpu.FormatRGBA16Float)
	shader, format, stride, extra := traceWGSL, gpu.FormatRGBA8Unorm, 4, 0
	if shade {
		shader, format, stride, extra = lightingWGSL, gpu.FormatRGBA16Float, 8, 128+32*len(rt.lights)
		// Reserve one direction and throughput per walk vertex only for materials that can perturb shading normals.
		for _, cm := range rt.maps {
			if cm != nil && (cm.normal != nil || cm.terrain != nil || len(cm.decals) > 0) {
				extra += 32 * (maxMicrosurfaceBounces - 1)
				break
			}
		}
	}
	mod, err := gpu.CompileWGSL(shader)
	if err != nil {
		return err
	}
	tree, err := rt.bvh.gpuTree(shade)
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
	input := make([]byte, batch*32, batch*(32+extra))
	rays, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: uint64(cap(input)), Usage: gpu.UsageStorage | gpu.UsageCopyDst})
	if err != nil {
		return err
	}
	defer rays.Close()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{Width: width, Height: uint32(height), Format: format, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc})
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
		Targets: []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}}, SampleCount: 1})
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
	if shade {
		// One slab per pass avoids growing a slice for each active pixel.
		lights := make([]directSample, batch*len(rt.lights))
		for i := range lanes {
			start := i * len(rt.lights)
			lanes[i].lighting.lights = lights[start : start : start+len(rt.lights)]
		}
	}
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
			rt := rt.recording()
			var query rayQuery
			if shade {
				query.batch = &lane.lighting
			}
			query.trace = func(r Ray, minT, maxT float32, kind rayKind) (Hit, bool) {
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
				out.Pix[pixel] = rt.renderPixel(inv, pixel%out.Width, pixel/out.Width, opts, lens, &query)
			}
		})
	}
	for {
		input = input[:batch*32]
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
			case lightingRay:
				// A lighting record carries the packed offset, coat roughness and mode (0 compact, 1 optical, 2 subsurface, 3 microsurface).
				ray.Origin.X = float32(len(input) / 16)
				ray.Origin.Y = lane.lighting.mat.ClearcoatRoughness
				if lane.lighting.extended {
					ray.Origin.Z = 1
					if lane.lighting.mapped {
						ray.Origin.Z = 3
					} else if lane.lighting.sub {
						ray.Origin.Z = 2
					}
					ray.Dir.X = dielectricF0(lane.lighting.mat.IOR)
					ray.Dir.Y = lane.lighting.mat.Transmission
				}
				ray.Dir.Z = lane.lighting.start
				input = lane.lighting.pack(input)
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
		out.HardwareReadbacks++
		if err := hw.LastError(); err != nil {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if len(pixels) != batch*stride {
			return fmt.Errorf("lightbake: GPU hit buffer size %d, expected %d", len(pixels), batch*stride)
		}
		for i := range lanes {
			lane := &lanes[i]
			if lane.next == nil {
				continue
			}
			p := pixels[i*stride:]
			if lane.kind == lightingRay {
				if lane.lighting.resolve(p, rt.bvh) {
					out.HardwareLightSamples += uint64(len(lane.lighting.lights))
				}
				continue
			}
			id := int(binary.LittleEndian.Uint32(p)&0xffffff) - 1
			if shade {
				byteAt := func(i int) int { return int(render3d.HalfToFloat32(binary.LittleEndian.Uint16(p[i:]))) }
				id = byteAt(0) + (byteAt(2) << 8) + (byteAt(4) << 16) - 1
			}
			lane.ok = id >= 0
			if !lane.ok {
				continue
			}
			if id >= len(rt.bvh.leafTris) {
				return fmt.Errorf("lightbake: invalid GPU triangle index %d", id)
			}
			r := lane.ray
			t := &rt.bvh.leafTris[id]
			// Reconstruct barycentrics from the selected triangle without quantizing distances or UVs in the hit target.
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
