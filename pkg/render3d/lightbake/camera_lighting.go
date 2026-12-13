package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// Keep the compact four-vector record for ordinary metallic-roughness and clearcoat surfaces.
func needsOpticalBRDF(m render3d.PBRMaterial) bool {
	return (m.IOR > 0 && m.IOR != 1.5) || m.Transmission != 0 || m.Sheen.Color != ([3]float32{}) || m.Anisotropy.Strength != 0 || m.Subsurface.Amount != 0
}

type directSample struct {
	dir    math3d.Vec3
	limit  float32
	weight math3d.Vec3
}

type directBatch struct {
	origin, n, v  math3d.Vec3
	extended, sub bool
	fn, back, ss  math3d.Vec3
	wrap          float32
	mat           render3d.PBRMaterial
	lights        []directSample
	result        math3d.Vec3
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
	if b.extended {
		m := b.mat
		tangent := render3d.AnisotropyTangent(b.n, m.Tangent, m.Anisotropy.Rotation)
		put(tangent, m.Anisotropy.Strength)
		c := m.Sheen.Color
		put(math3d.Vec3{X: nonNegativeOrZero(c[0]), Y: nonNegativeOrZero(c[1]), Z: nonNegativeOrZero(c[2])}, unitOrZero(m.Sheen.Roughness))
		put(b.ss, b.wrap)
		put(b.back, unitOrZero(m.Subsurface.Amount))
	}
	for _, s := range b.lights {
		put(s.dir, s.limit)
		side := float32(1)
		if b.sub {
			side = s.dir.Dot(b.fn)
		}
		put(s.weight, side)
	}
	return dst
}

func (b *directBatch) resolve(data []byte, bvh *BVH) bool {
	half := func(offset int) float32 { return render3d.HalfToFloat32(binary.LittleEndian.Uint16(data[offset:])) }
	b.result = math3d.Vec3{X: half(0), Y: half(2), Z: half(4)}
	// Retry ambiguous visibility (zero status) and saturated half-float results on the host.
	if half(6) > 0 && b.result.X < 65000 && b.result.Y < 65000 && b.result.Z < 65000 {
		return true
	}
	b.result = math3d.Vec3{}
	surf := surface{pbr: b.mat, ss: b.ss, ssWrap: b.wrap}
	for _, s := range b.lights {
		origin := b.origin
		if b.sub && s.dir.Dot(b.fn) < 0 {
			origin = b.back
		}
		if bvh.Occluded(Ray{Origin: origin, Dir: s.dir}, shadowTMin, s.limit) {
			continue
		}
		var f math3d.Vec3
		if b.sub {
			f = surf.evalCos(b.n, b.fn, b.v, s.dir)
		} else {
			f = surf.evalReflect(b.n, b.v, s.dir)
		}
		b.result = b.result.Add(mulVec3(f, s.weight))
	}
	return false
}

const lightingWGSL = tracePrelude + render3d.PBRReflectWGSL + render3d.MaterialBRDFWGSL + `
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
  let optical = rays[idx+1u];
  let extended = ray.z > 0.0;
  let sub = ray.z > 1.0;
  let first = base + select(4u,8u,extended);
  var sum = vec3<f32>(0.0);
  for(var j=0u;j<u32(origin.w);j=j+1u){
   let l = rays[first+2u*j];
   let weight = rays[first+1u+2u*j];
   var start = origin.xyz;
   if(sub && weight.w < 0.0){start=rays[base+7u].xyz;}
   let blocker = traverse(vec4<f32>(start,optical.z),l.xyz,l.w,true);
   if(blocker.x < -1.5){return vec4<f32>(0.0);}
   if(blocker.x < 0.0){
    var f = vec3<f32>(0.0);
    if(extended){
     let t = rays[base+4u];
     let sheen = rays[base+5u];
     let ss = rays[base+6u];
     let amount = rays[base+7u].w;
     let cosine = dot(n.xyz,l.xyz);
     if(weight.w>0.0 && cosine>0.0){
      let brdf = pbr_brdf_optical(n.xyz,t.xyz,v.xyz,l.xyz,color.xyz,n.w,v.w,0.0,0.0,t.w,sheen,amount,optical.x,optical.y);
      f = pbr_apply_clearcoat(brdf,n.xyz,v.xyz,l.xyz,color.w,ray.y);
     }
     if(sub){
      f = f * max(cosine,0.0);
      if(ss.w>=0.0 || (cosine<0.0 && weight.w<0.0)){
       f = f + ss.xyz * (material_subsurface_term(cosine,ss.w)/3.14159265);
      }
     }
    }else{
     f = pbr_brdf_clearcoat(n.xyz,n.xyz,v.xyz,l.xyz,color.xyz,n.w,v.w,color.w,ray.y);
    }
    sum = sum + f*weight.xyz;
   }
  }
  return vec4<f32>(sum,1.0);
 }
 if(ray.w<0.0){return vec4<f32>(0.0);}
 let r = rays[idx+1u];
 let hit = traverse(ray,r.xyz,r.w,false);
 let id = u32(hit.x+1.0);
 return vec4<f32>(f32(id & 255u),f32((id >> 8u) & 255u),f32((id >> 16u) & 255u),1.0);
}
`
