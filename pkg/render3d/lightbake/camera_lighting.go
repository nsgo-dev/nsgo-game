package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// The raster BRDF has a fixed dielectric F0 and no transmission, sheen, anisotropy or subsurface lobe.
func supportsDirectBRDF(m render3d.PBRMaterial) bool {
	return (m.IOR <= 0 || m.IOR == 1.5) && m.Transmission == 0 && m.Sheen.Color == ([3]float32{}) && m.Anisotropy.Strength == 0 && m.Subsurface.Amount == 0
}

type directSample struct {
	dir    math3d.Vec3
	limit  float32
	weight math3d.Vec3
}

type directBatch struct {
	origin, n, v math3d.Vec3
	mat          render3d.PBRMaterial
	lights       []directSample
	result       math3d.Vec3
}

func (b *directBatch) add(dir math3d.Vec3, limit float32, weight math3d.Vec3) {
	b.lights = append(b.lights, directSample{dir, min(limit, math.MaxFloat32), weight})
}

// Pack only active lights after the fixed ray records. Offsets are vec4 indices.
func (b *directBatch) pack(dst []byte) []byte {
	put := func(v math3d.Vec3, w float32) {
		for _, x := range [...]float32{v.X, v.Y, v.Z, w} {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(x))
		}
	}
	put(b.origin, float32(len(b.lights)))
	put(b.n, b.mat.Metallic)
	put(b.v, b.mat.Roughness)
	put(b.mat.BaseColor, b.mat.Clearcoat)
	for _, s := range b.lights {
		put(s.dir, s.limit)
		put(s.weight, shadowTMin)
	}
	return dst
}

func (b *directBatch) resolve(data []byte, bvh *BVH) {
	half := func(offset int) float32 { return render3d.HalfToFloat32(binary.LittleEndian.Uint16(data[offset:])) }
	b.result = math3d.Vec3{X: half(0), Y: half(2), Z: half(4)}
	// Avoid clipping a very bright reflection to the maximum half-float value.
	if b.result.X < 65000 && b.result.Y < 65000 && b.result.Z < 65000 {
		return
	}
	b.result = math3d.Vec3{}
	for _, s := range b.lights {
		if !bvh.Occluded(Ray{Origin: b.origin, Dir: s.dir}, shadowTMin, s.limit) {
			b.result = b.result.Add(mulVec3(render3d.EvaluatePBR(b.n, b.v, s.dir, b.mat), s.weight))
		}
	}
}

const lightingWGSL = tracePrelude + render3d.PBRReflectWGSL + `
@fragment
fn fs_main(@builtin(position) p: vec4<f32>) -> @location(0) vec4<f32> {
 let idx = (u32(p.y)*128u + u32(p.x))*2u;
 let ray = rays[idx];
 if (ray.w < -1.5) {
  let base = u32(ray.x);
  let origin = rays[base];
  let n = rays[base+1u];
  let v = rays[base+2u];
  let color = rays[base+3u];
  var sum = vec3<f32>(0.0);
  for(var j=0u;j<u32(origin.w);j=j+1u){
   let l = rays[base+4u+2u*j];
   let weight = rays[base+5u+2u*j];
   let blocker = traverse(vec4<f32>(origin.xyz,weight.w),l.xyz,l.w);
   if(blocker.x < 0.0){
    let f = pbr_brdf_clearcoat(n.xyz,n.xyz,v.xyz,l.xyz,color.xyz,n.w,v.w,color.w,ray.y);
    sum = sum + f*weight.xyz;
   }
  }
  return vec4<f32>(sum,1.0);
 }
 if(ray.w<0.0){return vec4<f32>(0.0);}
 let r = rays[idx+1u];
 let hit = traverse(ray,r.xyz,r.w);
 let id = u32(hit.x+1.0);
 return vec4<f32>(f32(id & 255u),f32((id >> 8u) & 255u),f32((id >> 16u) & 255u),1.0);
}
`
