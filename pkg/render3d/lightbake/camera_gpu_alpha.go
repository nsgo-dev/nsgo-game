package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Append mask data after the BVH so node skip offsets and triangle IDs stay unchanged. The low two bits of a caster tag hold sidedness. Higher bits hold zero (opaque), one (host retry), or a vec4 offset plus two.
type gpuMasks struct {
	data    []byte
	offsets map[*rgbaTexture]int
}

func (m *gpuMasks) put(values ...float32) {
	for _, f := range values {
		m.data = binary.LittleEndian.AppendUint32(m.data, math.Float32bits(f))
	}
}

func maskWrap(mode gpu.AddressMode) float32 {
	switch mode {
	case gpu.AddressClampToEdge:
		return 1
	case gpu.AddressMirrorRepeat:
		return 2
	}
	return 0
}

func (m *gpuMasks) record(at *alphaTester, t *bvhTriangle) int {
	cm := at.maps[t.matIdx]
	tex := cm.base
	// Negative thresholds encode the original triangle ID plus one for stochastic transparency. BVH leaf order is unrelated to the CPU hash.
	threshold := cm.alphaCutoff
	if cm.alphaMode == render3d.AlphaBlend {
		if t.origIdx < 0 || t.origIdx >= 1<<24 {
			return 1
		}
		threshold = -float32(t.origIdx + 1)
	} else if cm.alphaMode != render3d.AlphaMask || threshold < 0 {
		return 1
	}
	// Projected masks store three object-space position/normal pairs and one UV transform. Negative height distinguishes them from ordinary UV records.
	rows := 4
	projected := tex != nil && cm.triplanar && t.origIdx < len(at.tris.locals)
	if projected {
		rows = 8
	}
	// Bound the extra storage and keep the packed tag exactly representable as a float.
	const maxRows = (1 << 22) - 2
	if len(m.data)/16+rows > maxRows {
		return 1
	}
	var width, height, wu, wv float32
	offset := -1
	if tex != nil {
		var ok bool
		offset, ok = m.offsets[tex.rgbaTexture]
		if !ok {
			if (len(tex.pix)+3)/4 > maxRows-len(m.data)/16-rows {
				return 1
			}
			if m.offsets == nil {
				m.offsets = make(map[*rgbaTexture]int)
			}
			offset = len(m.data) / 16
			m.offsets[tex.rgbaTexture] = offset
			for _, p := range tex.pix {
				m.put(p.W)
			}
			for len(m.data)%16 != 0 {
				m.put(0)
			}
		}
		width, height, wu, wv = float32(tex.w), float32(tex.h), maskWrap(tex.wrapU), maskWrap(tex.wrapV)
		if tex.nearest {
			width = -width
		}
	}
	idx := len(m.data)/16 + 2
	if projected {
		corners := &at.tris.locals[t.origIdx]
		for i, extra := range [3]float32{cm.alpha, threshold, float32(offset)} {
			pos := corners[i].pos
			m.put(pos.X, pos.Y, pos.Z, extra)
		}
		m.put(width, -height, wu, wv)
		for i, corner := range corners {
			n := corner.normal
			weights := [3]float32{}
			weights[i] = 1
			m.put(n.X, n.Y, n.Z, cm.vertexColor(at.tris, t.origIdx, weights[0], weights[1], weights[2]).W)
		}
		m.put(cm.uv.Scale[0], cm.uv.Scale[1], cm.uv.Offset[0], cm.uv.Offset[1])
		return idx
	}
	corner := func(uv math3d.Vec2, w, u, v, extra float32) {
		m.put(uv.X, uv.Y, cm.vertexColor(at.tris, t.origIdx, w, u, v).W, extra)
	}
	uvs := [3]math3d.Vec2{t.uv0, t.uv1, t.uv2}
	if tex != nil {
		if tex.uv.second && t.origIdx < len(at.tris.secondUVs) {
			uvs = at.tris.secondUVs[t.origIdx]
		}
		for i := range uvs {
			uvs[i] = tex.uv.apply(uvs[i])
		}
	}
	corner(uvs[0], 1, 0, 0, cm.alpha)
	corner(uvs[1], 0, 1, 0, threshold)
	corner(uvs[2], 0, 0, 1, float32(offset))
	m.put(width, height, wu, wv)
	return idx
}

const maskWGSL = `
fn maskAddress(k:i32,n:i32,mode:f32)->u32{
 if(mode==1.0){return u32(clamp(k,0,n-1));}
 let period=select(n,n*2,mode==2.0);
 let j=((k%period)+period)%period;
 if(j>=n){return u32(period-1-j);}
 return u32(j);
}
fn maskPixel(base:u32,p:vec2<i32>,s:vec4<f32>)->f32{
 let w=i32(abs(s.x));
 let j=maskAddress(p.y,i32(s.y),s.w)*u32(w)+maskAddress(p.x,w,s.z);
 return tree[base+j/4u][j%4u];
}
// Return filtered alpha and an error bound. Negative alpha asks the caller to retry a discontinuous or imprecise lookup on the host.
fn filteredMask(tex:u32,s:vec4<f32>,uv:vec2<f32>,extent:vec2<f32>)->vec2<f32>{
 let xy=uv*abs(s.xy);
 let scale=extent*abs(s.xy);
 let err=0.000001*max(1.0,scale.x+scale.y);
 if(!(err<0.25)){return vec2<f32>(-1.0);}
 if(s.x<0.0){
  let f=fract(xy);
  if(min(min(f.x,f.y),min(1.0-f.x,1.0-f.y))<=err){return vec2<f32>(-1.0);}
  return vec2<f32>(maskPixel(tex,vec2<i32>(floor(xy)),s),0.0);
 }
 let pos=xy-vec2<f32>(0.5);
 let p=vec2<i32>(floor(pos));
 let f=fract(pos);
 let dx=vec2<i32>(1,0);
 let dy=vec2<i32>(0,1);
 let top=mix(maskPixel(tex,p,s),maskPixel(tex,p+dx,s),f.x);
 let bottom=mix(maskPixel(tex,p+dy,s),maskPixel(tex,p+dx+dy,s),f.x);
 return vec2<f32>(mix(top,bottom,f.y),err);
}
// Match cameraMaps.triplanarCoord after interpolating the object-space normal.
fn maskWeights(n:vec3<f32>)->vec3<f32>{
 let l2=dot(n,n);
 var axis=vec3<f32>(0.0,1.0,0.0);
 if(l2>1e-12 && l2<1e30){axis=n/sqrt(l2);}
 let q=max(abs(axis),vec3<f32>(0.0001));
 let sq=q*q;
 let power=sq*sq;
 return power/(power.x+power.y+power.z);
}
// WGSL represents each SplitMix64 word as (low, high). Compute the carry from the low product in 16-bit limbs so every intermediate fits in u32.
fn maskMul64(a:vec2<u32>,b:vec2<u32>)->vec2<u32>{
 let al=a.x&65535u;
 let ah=a.x>>16u;
 let bl=b.x&65535u;
 let bh=b.x>>16u;
 let mid=ah*bl+((al*bl)>>16u);
 let carry=ah*bh+(mid>>16u)+(((mid&65535u)+al*bh)>>16u);
 return vec2<u32>(a.x*b.x,carry+a.x*b.y+a.y*b.x);
}
fn maskMix64(x:vec2<u32>)->vec2<u32>{
 let lo=x.x+0x7f4a7c15u;
 let hi=x.y+0x9e3779b9u+select(0u,1u,lo<x.x);
 let a=vec2<u32>(lo,hi)^vec2<u32>((lo>>30u)|(hi<<2u),hi>>30u);
 let b=maskMul64(a,vec2<u32>(0x1ce4e5b9u,0xbf58476du));
 let c=b^vec2<u32>((b.x>>27u)|(b.y<<5u),b.y>>27u);
 let d=maskMul64(c,vec2<u32>(0x133111ebu,0x94d049bbu));
 return d^vec2<u32>((d.x>>31u)|(d.y<<1u),d.y>>31u);
}
// Keep the exact float bits and word order of rayTriangleHash, including signed zero.
fn maskRandom(origin:vec3<f32>,dir:vec3<f32>,tri:u32)->f32{
 let a=maskMix64(vec2<u32>(bitcast<u32>(origin.x),bitcast<u32>(origin.y)));
 let b=maskMix64(a^vec2<u32>(bitcast<u32>(origin.z),bitcast<u32>(dir.x)));
 let c=maskMix64(b^vec2<u32>(bitcast<u32>(dir.y),bitcast<u32>(dir.z)));
 let h=maskMix64(c^vec2<u32>(tri,0u));
 return f32(h.y>>8u)/16777216.0;
}
// 0 passes through, 1 blocks, 2 requests exact host visibility.
fn maskVisibility(code:u32,u:f32,v:f32,origin:vec3<f32>,dir:vec3<f32>)->u32{
 if(code==1u){return 2u;}
 let base=u32(tree[0].x);
 let idx=base+code-2u;
 let a=tree[idx];
 let b=tree[idx+1u];
 let c=tree[idx+2u];
 let attrib=a.xyz*(1.0-u-v)+b.xyz*u+c.xyz*v;
 var opacity=a.w*attrib.z;
 var tolerance=0.000002;
 if(c.w>=0.0){
  let samplerData=tree[idx+3u];
  let tex=base+u32(c.w);
  let extent=max(max(abs(a.xyz),abs(b.xyz)),abs(c.xyz));
  if(samplerData.y<0.0){
   let s=vec4<f32>(samplerData.x,-samplerData.y,samplerData.zw);
   let local=tree[idx+4u]*(1.0-u-v)+tree[idx+5u]*u+tree[idx+6u]*v;
   let wt=maskWeights(local.xyz);
   let uv=tree[idx+7u];
   let bound=vec2<f32>(max(extent.x,extent.z),max(extent.y,extent.z))*abs(uv.xy)+abs(uv.zw);
   // Skip negligible projections so an unused axis on a texel boundary cannot force a retry. Charge the entire omitted weight to the uncertainty bound.
   var x=vec2<f32>(0.0,1.0);
   var y=vec2<f32>(0.0,1.0);
   var z=vec2<f32>(0.0,1.0);
   if(wt.x>0.000001){x=filteredMask(tex,s,vec2<f32>(attrib.z,-attrib.y)*uv.xy+uv.zw,bound);}
   if(wt.y>0.000001){y=filteredMask(tex,s,attrib.xz*uv.xy+uv.zw,bound);}
   if(wt.z>0.000001){z=filteredMask(tex,s,vec2<f32>(attrib.x,-attrib.y)*uv.xy+uv.zw,bound);}
   if(min(min(x.x,y.x),z.x)<0.0){return 2u;}
   opacity=a.w*local.w*dot(wt,vec3<f32>(x.x,y.x,z.x));
   tolerance=tolerance+abs(a.w*local.w)*dot(wt,vec3<f32>(x.y,y.y,z.y));
  }else{
   let sampleAlpha=filteredMask(tex,samplerData,attrib.xy,extent.xy);
   if(sampleAlpha.x<0.0){return 2u;}
   opacity=opacity*sampleAlpha.x;
   tolerance=tolerance+sampleAlpha.y;
  }
 }
 var threshold=b.w;
 if(threshold<0.0){threshold=maskRandom(origin,dir,u32(-threshold)-1u);}
 if(abs(opacity-threshold)<=tolerance){return 2u;}
 return select(0u,1u,opacity>threshold);
}
`
