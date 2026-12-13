package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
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
	if cm.alphaMode != render3d.AlphaMask || (tex != nil && cm.triplanar) {
		return 1
	}
	// Bound the extra storage and keep the packed tag exactly representable as a float.
	const maxRows = (1 << 22) - 2
	if len(m.data)/16+4 > maxRows {
		return 1
	}
	var width, height, wu, wv float32
	offset := -1
	if tex != nil {
		var ok bool
		offset, ok = m.offsets[tex.rgbaTexture]
		if !ok {
			if (len(tex.pix)+3)/4 > maxRows-len(m.data)/16-4 {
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
	corner := func(uv math3d.Vec2, w, u, v, extra float32) {
		p := cm.texUV(uv)
		m.put(p.X, p.Y, cm.vertexColor(at.tris, t.origIdx, w, u, v).W, extra)
	}
	corner(t.uv0, 1, 0, 0, cm.alpha)
	corner(t.uv1, 0, 1, 0, cm.alphaCutoff)
	corner(t.uv2, 0, 0, 1, float32(offset))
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
// 0 passes through, 1 blocks, 2 requests exact host visibility.
fn maskVisibility(code:u32,u:f32,v:f32)->u32{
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
  let s=tree[idx+3u];
  let tex=base+u32(c.w);
  let xy=attrib.xy*abs(s.xy);
  let scale=max(max(abs(a.xy),abs(b.xy)),abs(c.xy))*abs(s.xy);
  let err=0.000001*max(1.0,scale.x+scale.y);
  if(!(err<0.25)){return 2u;}
  if(s.x<0.0){
   let f=fract(xy);
   if(min(min(f.x,f.y),min(1.0-f.x,1.0-f.y))<=err){return 2u;}
   opacity=opacity*maskPixel(tex,vec2<i32>(floor(xy)),s);
  }else{
   let pos=xy-vec2<f32>(0.5);
   let p=vec2<i32>(floor(pos));
   let f=fract(pos);
   let dx=vec2<i32>(1,0);
   let dy=vec2<i32>(0,1);
   let top=mix(maskPixel(tex,p,s),maskPixel(tex,p+dx,s),f.x);
   let bottom=mix(maskPixel(tex,p+dy,s),maskPixel(tex,p+dx+dy,s),f.x);
   opacity=opacity*mix(top,bottom,f.y);
   tolerance=tolerance+err;
  }
 }
 if(abs(opacity-b.w)<=tolerance){return 2u;}
 return select(0u,1u,opacity>=b.w);
}
`
