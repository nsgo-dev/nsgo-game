package lightbake

// Match microsurface.evalCos and walkEvalCos. The host samples one walk per hit and sends each vertex once for all lights.
const microWGSL = `
fn microEscape(l:vec3<f32>,ng:vec3<f32>,wp:vec4<f32>,wt:vec4<f32>)->f32{
 let z=dot(ng,l);
 let p=dot(wp.xyz,l);
 if(z<=0.0 || p<=0.0){return 0.0;}
 let area=p/wp.w+max(dot(wt.xyz,l),0.0)*wt.w;
 return min(1.0,z/area);
}

// The diffuse lobe uses the corrected shading normal and has no facet visibility factor.
fn microDiffuse(nd:vec3<f32>,v:vec3<f32>,l:vec3<f32>,color:vec4<f32>,metal:f32,optical:vec2<f32>)->vec3<f32>{
 let nl=dot(nd,l);
 let nv=dot(nd,v);
 if(nl<=0.0 || nv<=0.0){return vec3<f32>(0.0);}
 let f0=mix(vec3<f32>(optical.x),color.xyz,metal);
 let h=v+l;
 let len2=dot(h,h);
 var fresnel=f0;
 if(len2>1e-8){
  let t=clamp(1.0-dot(v,h/sqrt(len2)),0.0,1.0);
  fresnel=f0+(vec3<f32>(1.0)-f0)*(t*t*t*t*t);
 }
 let tv=clamp(1.0-max(nv,1e-4),0.0,1.0);
 let atten=1.0-color.w*(0.04+0.96*tv*tv*tv*tv*tv);
 return (vec3<f32>(1.0)-fresnel)*color.xyz*((1.0-metal)*(1.0-optical.y)*atten*nl/3.14159265);
}

fn microLight(base:u32,l:vec3<f32>,full:bool,optical:vec2<f32>,coatRough:f32)->vec3<f32>{
 let n=rays[base+1u];
 let view=rays[base+2u];
 let color=rays[base+3u];
 let wp=rays[base+4u];
 let wt=rays[base+5u];
 let nd=rays[base+6u];
 let vt=rays[base+7u];
 var sum=microDiffuse(nd.xyz,view.xyz,l,color,n.w,optical);
 let esc=microEscape(l,n.xyz,wp,wt);
 let side=dot(wt.xyz,l);
 let lt=l-wt.xyz*(2.0*side);
 var trapped=0.0;
 if(side>0.0){trapped=1.0-microEscape(lt,n.xyz,wp,wt);}
 let count=2u+select(0u,u32(vt.w),full);
 for(var i=0u;i<count;i=i+1u){
  var vi=view.xyz;
  var weight=vec3<f32>(nd.w);
  if(i==1u){
   vi=vt.xyz;
   weight=vec3<f32>(1.0-nd.w);
  }else if(i>=2u){
   let idx=base+8u+2u*(i-2u);
   vi=rays[idx].xyz;
   weight=rays[idx+1u].xyz;
  }
  if(all(weight==vec3<f32>(0.0)) || dot(wp.xyz,vi)<=0.0){continue;}
  for(var j=0u;j<2u;j=j+1u){
   let lo=select(l,lt,j==1u);
   let scale=dot(wp.xyz,lo)*select(esc,trapped,j==1u);
   if(scale>0.0){
    // Unit transmission suppresses the diffuse term of the shared optical BRDF.
    let glossy=pbr_brdf_optical(wp.xyz,wp.xyz,vi,lo,color.xyz,n.w,view.w,0.0,0.0,0.0,vec4<f32>(0.0),0.0,optical.x,1.0);
    sum=sum+weight*scale*pbr_apply_clearcoat(glossy,wp.xyz,vi,lo,color.w,coatRough);
   }
  }
 }
 return sum;
}
`
