package lightbake

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// rqCameraFeatures are the parts of the camera shader a scene needs. Each becomes a constant of the shader, so a scene pays neither the compile time nor the registers of what it does not use.
type rqCameraFeatures struct {
	layered    bool // some material has more than a metallic-roughness base: a coat, transmission, sheen, subsurface, anisotropy, specular inputs, a film or an IOR of its own
	normalMaps bool
	triplanar  bool
	glass      bool
	alphaTest  bool // some triangle lets rays through where its material says so
	shadowView bool // shadow rays see other triangles than the paths do
	rayFlags   bool // some object is hidden from some kinds of rays
	strays     bool // some emissive surface casts no shadow, so light sampling sees it through what shadow rays pass
	lens       bool
	adaptive   bool
	planned    bool // every pixel has a sample count of its own
	guides     bool // the film also holds what PassDenoise records
	sobol      bool // the paths draw from the Sobol sequence
	sky        bool // light sampling also looks for the sky
	portals    bool // through portals
	splitSky   bool // and sees it past other objects from diffuse lobes than from glossy ones
	clamps     bool // ClampDirect or ClampIndirect
	filter     bool // FilterGlossy
}

// filmStride is the bytes a pixel takes in the film: its sum, what adaptive sampling keeps, and the guides last.
func (f rqCameraFeatures) filmStride() int {
	n := 1
	if f.adaptive {
		n++
	}
	if f.guides {
		n += rqCamGuideVec4s
	}
	return 16 * n
}

// cameraFullWGSL returns the camera shader with f's parts.
func (f rqCameraFeatures) wgsl() string {
	var b strings.Builder
	if f.sobol {
		b.WriteString(strings.Replace(rqCommonWGSL, rqRandomWGSL, rqSobolRandomWGSL, 1))
	} else {
		b.WriteString(rqCommonWGSL)
		b.WriteString(rqIndependentRandomWGSL)
	}
	for _, c := range [...]struct {
		name string
		on   bool
	}{
		{"LAYERED", f.layered}, {"NORMAL_MAPS", f.normalMaps}, {"TRIPLANAR", f.triplanar}, {"GLASS", f.glass}, {"ALPHA", f.alphaTest},
		{"SHADOW_VIEW", f.shadowView}, {"RAY_FLAGS", f.rayFlags}, {"STRAYS", f.strays}, {"LENS", f.lens}, {"ADAPTIVE", f.adaptive}, {"PLANNED", f.planned}, {"GUIDES", f.guides},
		{"ENVIRONMENT", f.sky}, {"PORTALS", f.portals}, {"SPLIT_SKY", f.splitSky}, {"CLAMPS", f.clamps}, {"FILTER_GLOSSY", f.filter},
	} {
		fmt.Fprintf(&b, "const CAM_%s: bool = %t;\n", c.name, c.on)
	}
	for _, m := range [...]struct {
		name string
		bits uint8
	}{{"CAMERA", rqMaskPrimary}, {"SHADOW", rqMaskShadow}, {"DIFFUSE", rqMaskDiffuse}, {"GLOSSY", rqMaskGlossy}, {"TRANSMISSION", rqMaskTransmission}, {"STRAY", rqMaskStray}} {
		fmt.Fprintf(&b, "const CAM_MASK_%s: u32 = %du;\n", m.name, m.bits)
	}
	for _, set := range [...]struct {
		name string
		set  sampleSet
	}{{"PIXEL", setPixel}, {"LENS", setLens}, {"BSDF", setBSDF}, {"FRESNEL", setFresnel}, {"GLOSSY", setGlossy}, {"EMISSIVE", setEmissive}, {"LIGHT", setLight}, {"ENVIRONMENT", setEnvironment}} {
		fmt.Fprintf(&b, "const CAM_SET_%s: u32 = %du;\n", set.name, uint32(set.set))
	}
	fmt.Fprintf(&b, "const CAM_SOBOL_VERTICES: u32 = %du;\n", sobolVertices)
	fmt.Fprintf(&b, "const CAM_MATERIAL_VEC4S: u32 = %du;\n", rqCamMaterialVec4s)
	fmt.Fprintf(&b, "const CAM_FILM_VEC4S: u32 = %du;\n", f.filmStride()/16)
	fmt.Fprintf(&b, "const CAM_GUIDE_VEC4S: u32 = %du;\n", rqCamGuideVec4s)
	fmt.Fprintf(&b, "const CAM_SMOOTH_ALPHA: f32 = %g;\nconst CAM_SMOOTH_DIFFUSE: f32 = %g;\n", guideSmoothAlpha, guideSmoothDiffuse)
	for i, name := range rqCamMapNames {
		fmt.Fprintf(&b, "const CAM_MAP_%s: u32 = %du;\n", name, rqCamMaterialScalars+2*i)
	}
	b.WriteString(render3d.PBRReflectWGSL)
	b.WriteString(render3d.MaterialBRDFWGSL)
	b.WriteString(render3d.SpecularLayerWGSL)
	b.WriteString(rqCameraEnvironmentWGSL)
	b.WriteString(rqCameraPathsWGSL)
	b.WriteString(rqCameraFullBodyWGSL)
	return b.String()
}

// rqCameraFullBodyWGSL is cameraRadiance as a compute shader: one invocation traces a slice of its pixel's samples and adds them to the film in output. It mirrors the CPU's lobes, sampling probabilities and MIS weights, so the two estimate the same image; only their random numbers differ.
const rqCameraFullBodyWGSL = `
// What work holds: the camera's inverse view-projection matrix, the image and tile, and the lens.
const CAM_WORK_IMAGE: u32 = 4u;  // width, height, sky background scale, 1 / total emissive flux
const CAM_WORK_TILE: u32 = 5u;   // bits: x, y, width, height
const CAM_WORK_SLICE: u32 = 6u;  // bits: first sample, samples to take, first vec4 of the materials' records, unused; the last one is the adaptive error
const CAM_WORK_LENS: u32 = 7u;   // eye, focus; forward, sides; dx, rotation; dy, apothem; half side
const CAM_WORK_ENVIRONMENT: u32 = 12u; // bits: the size of the sky's grid, and in sky_cube the first vec4 of its rows and of the portals, the number of portals
const CAM_WORK_PATHS: u32 = 13u; // ClampDirect, ClampIndirect, FilterGlossy

fn cam_power_heuristic(pa: f32, pb: f32) -> f32 {
	let a2 = pa * pa;
	let d = a2 + pb * pb;
	if (!(d > 0.0)) {
		return 0.0;
	}
	return a2 / d;
}

fn cam_finite(v: f32) -> bool {
	return (bitcast<u32>(v) & 0x7f800000u) != 0x7f800000u;
}

fn cam_max3(v: vec3<f32>) -> f32 {
	return max(v.x, max(v.y, v.z));
}

fn cam_schlick(f0: f32, c: f32) -> f32 {
	let t = 1.0 - c;
	let t2 = t * t;
	return f0 + (1.0 - f0) * (t2 * t2 * t);
}

fn cam_eval_sky_bg(dir: vec3<f32>) -> vec3<f32> {
	if ((params.extra.y & 32u) == 0u) {
		return vec3<f32>(0.0);
	}
	var sky_col = params.sky_solid.xyz;
	if ((params.extra.y & 8u) != 0u) {
		sky_col = sample_sky_cube(dir);
	} else if ((params.extra.y & 4u) != 0u) {
		let rdir = vec3<f32>(dot(params.sky_rot0.xyz, dir), dot(params.sky_rot1.xyz, dir), dot(params.sky_rot2.xyz, dir));
		let y = clamp(rdir.y, -1.0, 1.0);
		if (y >= 0.0) {
			sky_col = mix(params.sky_solid.xyz, params.sky_zenith.xyz, sqrt(y));
		} else {
			sky_col = mix(params.sky_solid.xyz, params.sky_ground.xyz, sqrt(-y));
		}
	}
	return sky_col * work[CAM_WORK_IMAGE].z;
}

fn cam_transform_point_inv_vp(p: vec3<f32>) -> vec3<f32> {
	let c = work[0] * p.x + work[1] * p.y + work[2] * p.z + work[3];
	if (abs(c.w) > 1e-12) {
		return c.xyz / c.w;
	}
	return c.xyz;
}

// ---- Material maps ----

// CamUV is texCoord: where a hit reads its material's maps.
struct CamUV {
	uv0: vec2<f32>,
	uv1: vec2<f32>,
	x: vec2<f32>,
	y: vec2<f32>,
	z: vec2<f32>,
	weights: vec3<f32>,
	local_n: vec3<f32>,
	triplanar: bool,
}

fn cam_uv(tri: RQTri, bary: vec2<f32>) -> CamUV {
	var c: CamUV;
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	c.uv0 = vec2<f32>(tri.v0_u0.w, tri.e1_v0.w) * bw + vec2<f32>(tri.n0_u1.w, tri.n1_v1.w) * bary.x + vec2<f32>(tri.n2_u2.w, tri.fn_v2.w) * bary.y;
	c.uv1 = c.uv0;
	if ((tri.meta.x & 8u) != 0u) {
		let at = (tri.meta.x >> 4u) + select(0u, 3u, (tri.meta.x & 4u) != 0u);
		let a = bitcast<vec4<f32>>(materials_aux[at]);
		let b = bitcast<vec4<f32>>(materials_aux[at + 1u]);
		c.uv1 = a.xy * bw + a.zw * bary.x + b.xy * bary.y;
	}
	if (CAM_TRIPLANAR && tri.meta.w != RQ_NONE_U32) {
		let lo = tri.meta.w;
		let p = bitcast<vec4<f32>>(materials_aux[lo]).xyz * bw + bitcast<vec4<f32>>(materials_aux[lo + 1u]).xyz * bary.x + bitcast<vec4<f32>>(materials_aux[lo + 2u]).xyz * bary.y;
		let nr = bitcast<vec4<f32>>(materials_aux[lo + 3u]).xyz * bw + bitcast<vec4<f32>>(materials_aux[lo + 4u]).xyz * bary.x + bitcast<vec4<f32>>(materials_aux[lo + 5u]).xyz * bary.y;
		let l2 = dot(nr, nr);
		c.local_n = vec3<f32>(0.0, 1.0, 0.0);
		if (l2 > 1e-12 && l2 < 1e30) {
			c.local_n = nr / sqrt(l2);
		}
		let a = max(abs(c.local_n), vec3<f32>(1e-4));
		let a2 = a * a;
		let w = a2 * a2;
		c.weights = w / max(w.x + w.y + w.z, 1e-6);
		c.x = vec2<f32>(p.z, -p.y);
		c.y = vec2<f32>(p.x, p.z);
		c.z = vec2<f32>(p.x, -p.y);
		c.triplanar = true;
	}
	return c;
}

fn cam_map_present(rec: u32) -> bool {
	return materials_aux[rec].x != RQ_NONE_U32;
}

// cam_map_at reads the map recorded at rec at uv, before its transform.
fn cam_map_at(rec: u32, uv: vec2<f32>, srgb: bool) -> vec4<f32> {
	let a = materials_aux[rec];
	let b = bitcast<vec4<f32>>(materials_aux[rec + 1u]);
	let at = vec2<f32>(bitcast<f32>(a.z) * uv.x + bitcast<f32>(a.w) * uv.y + b.x, b.y * uv.x + b.z * uv.y + b.w);
	if (srgb) {
		return sample_tex_srgb(a.x, at, a.y & 255u);
	}
	return sample_tex_linear(a.x, at, a.y & 255u);
}

fn cam_map(rec: u32, c: ptr<function, CamUV>, srgb: bool) -> vec4<f32> {
	if (CAM_TRIPLANAR && (*c).triplanar) {
		// A loop, since every one of the many calls is compiled into the shader on its own.
		var sum = vec4<f32>(0.0);
		var at = array<vec2<f32>, 3>((*c).x, (*c).y, (*c).z);
		for (var i = 0u; i < 3u; i = i + 1u) {
			sum = sum + cam_map_at(rec, at[i], srgb) * (*c).weights[i];
		}
		return sum;
	}
	return cam_map_at(rec, select((*c).uv0, (*c).uv1, (materials_aux[rec].y & 256u) != 0u), srgb);
}

fn cam_material(mi: u32) -> u32 {
	return bitcast<u32>(work[CAM_WORK_SLICE].z) + mi * CAM_MATERIAL_VEC4S;
}

fn cam_emission(tri: RQTri, bary: vec2<f32>) -> vec3<f32> {
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return vec3<f32>(0.0);
	}
	let e = bitcast<vec4<f32>>(materials_aux[mi * 6u + 1u]).xyz;
	let rec = cam_material(mi) + CAM_MAP_EMISSIVE;
	if (!cam_map_present(rec) || !(e.x > 0.0 || e.y > 0.0 || e.z > 0.0)) {
		return e;
	}
	var uv = cam_uv(tri, bary);
	return e * cam_map(rec, &uv, true).xyz;
}

// cam_hash is a uniform number in [0, 1) that depends only on a ray and a triangle, as rayTriangleHash is.
fn cam_hash(o: vec3<f32>, d: vec3<f32>, tri: u32) -> f32 {
	var h = bitcast<u32>(o.x);
	h = (h ^ (h >> 16u)) * 0x7feb352du + bitcast<u32>(o.y);
	h = (h ^ (h >> 15u)) * 0x846ca68bu + bitcast<u32>(o.z);
	h = (h ^ (h >> 16u)) * 0x7feb352du + bitcast<u32>(d.x);
	h = (h ^ (h >> 15u)) * 0x846ca68bu + bitcast<u32>(d.y);
	h = (h ^ (h >> 16u)) * 0x7feb352du + bitcast<u32>(d.z);
	h = (h ^ (h >> 15u)) * 0x846ca68bu + tri;
	h = (h ^ (h >> 16u)) * 0x7feb352du;
	h = (h ^ (h >> 15u)) * 0x846ca68bu;
	h = h ^ (h >> 16u);
	return f32(h >> 8u) * (1.0 / 16777216.0);
}

// cam_stops reports whether triangle ti stops the ray, which passes an alpha-masked surface below its cutoff and a blended one with probability 1 - alpha.
fn cam_stops(ti: u32, bary: vec2<f32>, o: vec3<f32>, d: vec3<f32>) -> bool {
	let tri = tris[ti];
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return true;
	}
	let mb = mi * 6u;
	let flags = materials_aux[mb + 3u].w;
	if ((flags & 17u) == 0u) {
		return true;
	}
	var opacity = bitcast<vec4<f32>>(materials_aux[mb]).w;
	if (tri.meta.z != RQ_NONE_U32) {
		opacity = opacity * eval_tri_vcolor(tri, bary).w;
	}
	let rec = cam_material(mi) + CAM_MAP_BASE;
	if (cam_map_present(rec)) {
		var uv = cam_uv(tri, bary);
		opacity = opacity * cam_map(rec, &uv, false).w;
	}
	if ((flags & 1u) != 0u) {
		return opacity >= bitcast<vec4<f32>>(materials_aux[mb + 1u]).w;
	}
	return cam_hash(o, d, ti) < opacity;
}

fn cam_trace(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32, mask: u32) -> RayIntersection {
	var q: ray_query;
	rayQueryInitialize(&q, rq_scene, RayDesc(RAY_FLAG_CULL_BACK_FACING, mask, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		if (CAM_ALPHA) {
			let c = rayQueryGetCandidateIntersection(&q);
			if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
				if (cam_stops(c.instance_custom_data + c.primitive_index, c.barycentrics, origin, dir)) {
					rayQueryConfirmIntersection(&q);
				}
			}
		}
	}
	return rayQueryGetCommittedIntersection(&q);
}

fn cam_occluded(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32, mask: u32) -> bool {
	var q: ray_query;
	rayQueryInitialize(&q, rq_scene, RayDesc(RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_CULL_BACK_FACING, mask, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		if (CAM_ALPHA) {
			let c = rayQueryGetCandidateIntersection(&q);
			if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
				if (cam_stops(c.instance_custom_data + c.primitive_index, c.barycentrics, origin, dir)) {
					rayQueryConfirmIntersection(&q);
				}
			}
		}
	}
	let h = rayQueryGetCommittedIntersection(&q);
	return h.kind != RAY_QUERY_INTERSECTION_NONE;
}

// ---- Surface ----

// CamProbs are the probabilities surface samples its lobes with, seen from one direction.
struct CamProbs {
	diffuse: f32,
	spec: f32,
	coat: f32,
	trans: f32,
	sub: f32,
	coat_atten: f32,
}

// CamVertex is a path vertex: its frame, its material as surface holds it, and its microsurface when it is normal-mapped.
struct CamVertex {
	n: vec3<f32>,
	fn_v: vec3<f32>,
	bias: f32, // see rq_ray_bias
	edge: RQEdge,
	v: vec3<f32>,
	base: vec3<f32>,
	metallic: f32,
	roughness: f32,
	alpha: f32,
	occlusion: f32,
	unlit: bool,
	pr: CamProbs,

	f0: vec3<f32>,
	taken0: vec3<f32>,
	f90: f32,
	film: vec3<f32>,      // factor, IOR, thickness
	film_base: vec3<f32>, // reflectance at normal incidence of the dielectric below the film
	ior: f32,
	trans: f32,
	coat: f32,
	coat_roughness: f32,
	coat_alpha: f32,
	aniso: f32,
	tangent: vec3<f32>,
	sheen: vec4<f32>,
	ss: vec3<f32>,
	ss_amount: f32,
	ss_wrap: f32,

	micro: bool,
	wp: vec3<f32>,
	wt: vec3<f32>,
	vt: vec3<f32>,
	nd: vec3<f32>,
	cos_p: f32,
	tan_p: f32,
	share: f32,
	p_diffuse: f32,
	pt: CamProbs, // wp's lobes seen from vt; pr are those seen from v

	shown_diffuse: vec3<f32>,  // the diffuse, sheen and subsurface part of what cam_eval_cos returned last
	direct_diffuse: vec3<f32>, // the same part of what cam_direct_light returned
	sky_share: vec3<f32>,      // the same part of what cam_environment_light returned, as a share of it
}

fn cam_ggx_alpha(roughness: f32) -> f32 {
	let r = clamp(roughness, 0.045, 1.0);
	return r * r;
}

struct CamFresnel {
	reflected: vec3<f32>,
	taken: vec3<f32>,
	under_film: f32,
}

// cam_fresnel is surface.fresnel: what the specular lobe reflects at cosine c to the microfacet, and what it takes from the base.
fn cam_fresnel(s: ptr<function, CamVertex>, c: f32) -> CamFresnel {
	var f: CamFresnel;
	let t = clamp(1.0 - c, 0.0, 1.0);
	let t2 = t * t;
	let t5 = t2 * t2 * t;
	f.reflected = (*s).f0 + (vec3<f32>((*s).f90) - (*s).f0) * t5;
	f.taken = f.reflected;
	if (CAM_LAYERED) {
		f.taken = (*s).taken0 + (vec3<f32>((*s).f90) - (*s).taken0) * t5;
		if ((*s).film.x > 0.0) {
			let w = specular_film_at(c, (*s).film.y, (*s).film.z);
			let d = specular_film_reflectance(w, (*s).film_base);
			var m = d;
			if ((*s).metallic > 0.0) {
				m = specular_film_reflectance(w, (*s).base);
			}
			f.under_film = cam_max3(d);
			f.reflected = mix(f.reflected, mix(d, m, (*s).metallic), (*s).film.x);
			f.taken = mix(f.taken, vec3<f32>(f.under_film), (*s).film.x);
		}
	}
	return f;
}

// cam_probs weighs the lobes for n.v = ndotv, as newSurface does.
fn cam_probs(s: ptr<function, CamVertex>, ndotv: f32) -> CamProbs {
	var p: CamProbs;
	let nv = clamp(ndotv, 1e-4, 1.0);
	let f = cam_fresnel(s, nv);
	let base_lum = max(luminance3((*s).base), 0.0);
	p.coat_atten = 1.0;
	var w_spec = luminance3(f.reflected);
	var weighed = luminance3(f.taken);
	var w_diff = (1.0 - (*s).metallic) * base_lum;
	var w_trans = 0.0;
	var w_coat = 0.0;
	var w_sub = 0.0;
	if (CAM_LAYERED) {
		w_spec = max(w_spec, 0.01 * (*s).f90);
		if ((*s).film.x > 0.0) {
			let bare = luminance3((*s).taken0 + (vec3<f32>((*s).f90) - (*s).taken0) * pow(1.0 - nv, 5.0));
			w_spec = max(w_spec, 0.01 * (*s).film.x);
			weighed = min(min(bare, weighed), 0.95);
		}
		w_coat = (*s).coat * cam_schlick(0.04, nv);
		p.coat_atten = 1.0 - w_coat;
		w_spec = w_spec * p.coat_atten;
		w_trans = w_diff * (*s).trans * (1.0 - weighed) * p.coat_atten;
		w_diff = w_diff * (1.0 - (*s).trans) * (1.0 - weighed) * p.coat_atten;
		if ((*s).ss_amount > 0.0) {
			w_diff = w_diff * (1.0 - (*s).ss_amount);
			w_sub = max(luminance3((*s).ss), 0.0);
		}
		w_diff = w_diff + cam_max3((*s).sheen.xyz) * p.coat_atten;
	} else {
		w_diff = w_diff * (1.0 - weighed);
	}
	let sum = w_spec + w_diff + w_trans + w_coat + w_sub;
	if (sum > 1e-8) {
		p.diffuse = w_diff / sum;
		p.spec = w_spec / sum;
		p.trans = w_trans / sum;
		p.coat = w_coat / sum;
		p.sub = w_sub / sum;
	}
	return p;
}

// cam_dielectric_f0 is dielectricF0.
fn cam_dielectric_f0(ior: f32) -> f32 {
	if (!(ior > 0.0)) {
		return 0.04;
	}
	let r = (ior - 1.0) / (ior + 1.0);
	return r * r;
}

// cam_curvature is bvhTriangle.curvature.
fn cam_curvature(tri: RQTri) -> f32 {
	let n0 = safe_norm(tri.n0_u1.xyz, vec3<f32>(0.0));
	let d1 = safe_norm(tri.n1_v1.xyz, vec3<f32>(0.0)) - n0;
	let d2 = safe_norm(tri.n2_u2.xyz, vec3<f32>(0.0)) - n0;
	let e1 = tri.e1_v0.xyz;
	let e2 = tri.e2_area.xyz;
	let g11 = dot(e1, e1);
	let g12 = dot(e1, e2);
	let g22 = dot(e2, e2);
	let det = g11 * g22 - g12 * g12;
	if (!(det > 0.0)) {
		return 0.0;
	}
	let f = (dot(d1, d1) * g22 - 2.0 * dot(d1, d2) * g12 + dot(d2, d2) * g11) / det;
	return sqrt(max(f, 0.0) * 0.5);
}

fn cam_corner_tangent(tri: RQTri, bary: vec2<f32>) -> vec4<f32> {
	if ((tri.meta.x & 4u) == 0u) {
		return vec4<f32>(0.0);
	}
	let at = tri.meta.x >> 4u;
	let a = bitcast<vec4<f32>>(materials_aux[at]);
	let b = bitcast<vec4<f32>>(materials_aux[at + 1u]).xyz;
	let c = bitcast<vec4<f32>>(materials_aux[at + 2u]).xyz;
	return vec4<f32>(a.xyz * (1.0 - bary.x - bary.y) + b * bary.x + c * bary.y, a.w);
}

// cam_mapped_normal returns the normal-mapped shading normal of a hit whose interpolated normal toward the ray's side is n, as perturbNormal and triplanarNormal do.
fn cam_mapped_normal(tri: RQTri, bary: vec2<f32>, uv: ptr<function, CamUV>, n: vec3<f32>, flipped: bool, em: u32) -> vec3<f32> {
	let rec = em + CAM_MAP_NORMAL;
	let scale = bitcast<f32>(materials_aux[em + 6u].y);
	if (CAM_TRIPLANAR && (*uv).triplanar) {
		let bits = materials_aux[em].w;
		let us = select(1.0, -1.0, (bits & 2u) != 0u);
		let vs = select(1.0, -1.0, (bits & 4u) != 0u);
		let sx = cam_map_at(rec, (*uv).x, false).xyz * 2.0 - vec3<f32>(1.0);
		let sy = cam_map_at(rec, (*uv).y, false).xyz * 2.0 - vec3<f32>(1.0);
		let sz = cam_map_at(rec, (*uv).z, false).xyz * 2.0 - vec3<f32>(1.0);
		let ln = (*uv).local_n;
		let nx = vec3<f32>(sx.z * ln.x, ln.y + sx.y * scale * vs, ln.z + sx.x * scale * us);
		let ny = vec3<f32>(ln.x + sy.x * scale * us, sy.z * ln.y, ln.z - sy.y * scale * vs);
		let nz = vec3<f32>(ln.x + sz.x * scale * us, ln.y + sz.y * scale * vs, sz.z * ln.z);
		let o = nx * (*uv).weights.x + ny * (*uv).weights.y + nz * (*uv).weights.z;
		let wn = bitcast<vec4<f32>>(materials_aux[em + 8u]).xyz * o.x + bitcast<vec4<f32>>(materials_aux[em + 9u]).xyz * o.y + bitcast<vec4<f32>>(materials_aux[em + 10u]).xyz * o.z;
		if (dot(wn, wn) <= 1e-12) {
			return n;
		}
		return normalize(wn) * select(1.0, -1.0, flipped);
	}
	let tan = cam_corner_tangent(tri, bary);
	let n0 = n * select(1.0, -1.0, flipped);
	var t = tan.xyz - n0 * dot(n0, tan.xyz);
	if (dot(t, t) <= 1e-12) {
		return n;
	}
	t = normalize(t);
	var b = cross(n0, t) * select(1.0, -1.0, tan.w < 0.0);
	if (flipped) {
		t = -t;
		b = -b;
	}
	let s = cam_map(rec, uv, false).xyz * 2.0 - vec3<f32>(1.0);
	let p = t * (s.x * scale) + b * (s.y * scale) + n * s.z;
	if (dot(p, p) <= 1e-12) {
		return n;
	}
	return normalize(p);
}

// cam_valid_reflection is ensureValidReflection.
fn cam_valid_reflection(ng: vec3<f32>, v: vec3<f32>, n: vec3<f32>) -> vec3<f32> {
	let iz = dot(v, ng);
	if (iz <= 0.0) {
		return n;
	}
	let threshold = min(0.9 * iz, 0.01);
	if (dot(n * (2.0 * dot(n, v)) - v, ng) >= threshold) {
		return n;
	}
	var x = n - ng * dot(n, ng);
	let xl = length(x);
	if (xl < 1e-7) {
		return ng;
	}
	x = x / xl;
	let ix = dot(v, x);
	let a = ix * ix + iz * iz;
	let b = sqrt(max(ix * ix * (a - threshold * threshold), 0.0));
	let c = iz * threshold + a;
	var best = 1e30;
	var res = ng;
	for (var i = 0u; i < 2u; i = i + 1u) {
		let z = 0.5 * (c + select(b, -b, i == 1u)) / a;
		if (!(z > 1e-5 && z <= 1.0 + 1e-5)) {
			continue;
		}
		let cx = sqrt(max(1.0 - z, 0.0));
		let cz = sqrt(z);
		let d = abs(2.0 * (cx * ix + cz * iz) * cz - iz - threshold);
		if (d < best) {
			best = d;
			res = x * cx + ng * cz;
		}
	}
	return res;
}

// cam_shade fills s, whose frame is set, with the material at a hit: rayTracer.shade, newSurface and newMicrosurface.
fn cam_shade(s: ptr<function, CamVertex>, tri: RQTri, bary: vec2<f32>, dir: vec3<f32>) {
	(*s).occlusion = 1.0;
	(*s).f90 = 1.0;
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return;
	}
	let mb = mi * 6u;
	let em = cam_material(mi);
	var uv = cam_uv(tri, bary);
	let flags = materials_aux[mb + 3u].w;
	let base_met = bitcast<vec4<f32>>(materials_aux[mb + 4u]);
	let rough_occ = bitcast<vec4<f32>>(materials_aux[mb + 5u]);

	var base = base_met.xyz;
	if (cam_map_present(em + CAM_MAP_BASE)) {
		base = base * cam_map(em + CAM_MAP_BASE, &uv, true).xyz;
	}
	if (tri.meta.z != RQ_NONE_U32) {
		base = base * max(eval_tri_vcolor(tri, bary).xyz, vec3<f32>(0.0));
	}
	(*s).base = max(base, vec3<f32>(0.0));
	(*s).unlit = (flags & 8u) != 0u;
	if ((*s).unlit) {
		return;
	}
	var metallic = base_met.w;
	var roughness = rough_occ.x;
	if (cam_map_present(em + CAM_MAP_MR)) {
		let mr = cam_map(em + CAM_MAP_MR, &uv, false);
		roughness = roughness * mr.y;
		metallic = metallic * mr.z;
	}
	metallic = clamp(metallic, 0.0, 1.0);
	roughness = clamp(roughness, 0.0, 1.0);
	if (CAM_FILTER_GLOSSY) {
		roughness = max(roughness, sqrt(cam_alpha_floor));
	}
	(*s).metallic = metallic;
	(*s).roughness = roughness;
	(*s).alpha = cam_ggx_alpha(roughness);
	if (cam_map_present(em + CAM_MAP_OCCLUSION)) {
		(*s).occlusion = 1.0 + rough_occ.y * (cam_map(em + CAM_MAP_OCCLUSION, &uv, false).x - 1.0);
	}
	let n = (*s).n;
	(*s).f0 = mix(vec3<f32>(0.04), (*s).base, metallic);
	(*s).taken0 = (*s).f0;
	if (CAM_LAYERED) {
		let trans_ior = bitcast<vec4<f32>>(materials_aux[em]);
		(*s).trans = trans_ior.x;
		(*s).ior = trans_ior.y;
		if (cam_map_present(em + CAM_MAP_TRANSMISSION)) {
			(*s).trans = clamp((*s).trans * cam_map(em + CAM_MAP_TRANSMISSION, &uv, false).x, 0.0, 1.0);
		}
		var coat = bitcast<vec4<f32>>(materials_aux[em + 1u]);
		if (CAM_FILTER_GLOSSY) {
			coat.y = max(coat.y, sqrt(cam_alpha_floor));
		}
		(*s).coat = coat.x;
		(*s).coat_roughness = coat.y;
		(*s).coat_alpha = cam_ggx_alpha(coat.y);
		(*s).aniso = coat.z;
		if (coat.z != 0.0) {
			(*s).tangent = material_rotate_tangent(n, cam_corner_tangent(tri, bary).xyz, coat.w);
		}
		var sheen = bitcast<vec4<f32>>(materials_aux[em + 2u]);
		if (cam_map_present(em + CAM_MAP_SHEEN_COLOR)) {
			sheen = vec4<f32>(sheen.xyz * cam_map(em + CAM_MAP_SHEEN_COLOR, &uv, true).xyz, sheen.w);
		}
		if (cam_map_present(em + CAM_MAP_SHEEN_ROUGHNESS)) {
			sheen.w = sheen.w * cam_map(em + CAM_MAP_SHEEN_ROUGHNESS, &uv, false).w;
		}
		(*s).sheen = sheen;
		var spec = bitcast<vec4<f32>>(materials_aux[em + 3u]);
		if (cam_map_present(em + CAM_MAP_SPECULAR)) {
			spec.w = spec.w * cam_map(em + CAM_MAP_SPECULAR, &uv, false).w;
		}
		if (cam_map_present(em + CAM_MAP_SPECULAR_COLOR)) {
			spec = vec4<f32>(spec.xyz * cam_map(em + CAM_MAP_SPECULAR_COLOR, &uv, true).xyz, spec.w);
		}
		let f0d = trans_ior.z;
		let d = min(vec3<f32>(f0d) * spec.xyz, vec3<f32>(1.0)) * spec.w;
		(*s).f0 = mix(d, (*s).base, metallic);
		(*s).taken0 = mix(vec3<f32>(cam_max3(d)), (*s).base, metallic);
		(*s).f90 = mix(spec.w, 1.0, metallic);
		(*s).film_base = d;
		(*s).film = cam_film(em, &uv);
		var ss = bitcast<vec4<f32>>(materials_aux[em + 5u]);
		if (ss.w > 0.0) {
			var radius = bitcast<f32>(materials_aux[em + 6u].x);
			if (cam_map_present(em + CAM_MAP_SUBSURFACE)) {
				ss.w = ss.w * cam_map(em + CAM_MAP_SUBSURFACE, &uv, false).w;
			}
			if (cam_map_present(em + CAM_MAP_SUBSURFACE_COLOR)) {
				ss = vec4<f32>(ss.xyz * cam_map(em + CAM_MAP_SUBSURFACE_COLOR, &uv, true).xyz, ss.w);
			}
			if (cam_map_present(em + CAM_MAP_THICKNESS)) {
				radius = radius * cam_map(em + CAM_MAP_THICKNESS, &uv, false).y;
			}
			ss.w = clamp(ss.w, 0.0, 1.0);
			var curvature = 0.0;
			if (radius > 0.0) {
				curvature = cam_curvature(tri);
			}
			(*s).ss_amount = ss.w;
			(*s).ss = (*s).base * ss.xyz * (ss.w * (1.0 - metallic) * (1.0 - (*s).trans));
			(*s).ss_wrap = material_subsurface_wrap_curved(radius, curvature);
		}
	}
	if (CAM_NORMAL_MAPS && cam_map_present(em + CAM_MAP_NORMAL) && (materials_aux[em].w & 8u) != 0u) {
		let flipped = (tri.meta.x & 1u) != 0u && dot(tri.fn_v2.xyz, dir) > 0.0;
		// The map bends the normal the hit reports, even where that one faces away from the viewer and shading uses the triangle's.
		let mapped = cam_mapped_normal(tri, bary, &uv, hit_normals(tri, bary, dir)[0], flipped, em);
		if (dot(mapped, dir) < 0.0) {
			cam_bend(s, mapped);
			if ((*s).micro) {
				return;
			}
		}
	}
	(*s).pr = cam_probs(s, dot((*s).n, (*s).v));
}

// cam_film returns the thin film at a hit: its factor, 0 without one, IOR and thickness.
fn cam_film(em: u32, uv: ptr<function, CamUV>) -> vec3<f32> {
	let f = bitcast<vec4<f32>>(materials_aux[em + 4u]);
	if (!(f.x > 0.0)) {
		return vec3<f32>(0.0);
	}
	var factor = f.x;
	var thickness = f.w;
	if (cam_map_present(em + CAM_MAP_FILM)) {
		factor = factor * cam_map(em + CAM_MAP_FILM, uv, false).x;
	}
	if (cam_map_present(em + CAM_MAP_FILM_THICKNESS)) {
		thickness = f.z + (f.w - f.z) * cam_map(em + CAM_MAP_FILM_THICKNESS, uv, false).y;
	}
	if (!(factor > 0.0) || !(thickness > 0.0)) {
		return vec3<f32>(0.0);
	}
	return vec3<f32>(min(factor, 1.0), f.y, thickness);
}

struct CamLobes {
	diffuse: vec3<f32>,
	glossy: vec3<f32>,
}

fn cam_lobes(s: ptr<function, CamVertex>, n: vec3<f32>, v: vec3<f32>, l: vec3<f32>) -> CamLobes {
	var out: CamLobes;
	let ndotl = dot(n, l);
	let ndotv_raw = dot(n, v);
	if (ndotl <= 0.0 || ndotv_raw <= 0.0) {
		return out;
	}
	let ndotv = max(ndotv_raw, 1e-4);
	var ndoth = 0.0;
	var vdoth = 1.0;
	var dv = 0.0;
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	let halfway = h_len2 > 1e-8;
	var h = n;
	if (halfway) {
		h = h_raw / sqrt(h_len2);
		ndoth = max(dot(n, h), 0.0);
		vdoth = clamp(dot(v, h), 0.0, 1.0);
		dv = cam_ggx(s, (*s).alpha, (*s).aniso, n, v, l, h, ndotl, ndotv, ndoth);
	}
	let f = cam_fresnel(s, vdoth);
	var taken = f.taken;
	var kd = (1.0 - (*s).metallic) * RQ_INV_PI;
	if (CAM_LAYERED) {
		kd = kd * (1.0 - (*s).trans) * (1.0 - (*s).ss_amount);
		if ((*s).film.x > 0.0 && kd > 0.0) {
			// takenDiffusely: the base also loses at least what the film reflects at the view angle.
			let view = cam_max3(specular_film_reflectance(specular_film_at(ndotv, (*s).film.y, (*s).film.z), (*s).film_base));
			taken = taken + vec3<f32>(max(view - f.under_film, 0.0) * (*s).film.x);
		}
	}
	out.diffuse = (vec3<f32>(1.0) - taken) * (*s).base * kd;
	out.glossy = f.reflected * dv;
	if (CAM_LAYERED) {
		let sm = cam_max3((*s).sheen.xyz);
		if (sm > 0.0 && halfway) {
			let scale = 1.0 - sm * max(material_sheen_albedo(ndotv, (*s).sheen.w), material_sheen_albedo(ndotl, (*s).sheen.w));
			out.diffuse = out.diffuse * scale + (*s).sheen.xyz * material_sheen_charlie(ndoth, ndotv, ndotl, (*s).sheen.w);
			out.glossy = out.glossy * scale;
		}
		if ((*s).coat > 0.0) {
			let atten = 1.0 - (*s).coat * cam_schlick(0.04, clamp(ndotv, 0.0, 1.0));
			out.diffuse = out.diffuse * atten;
			out.glossy = out.glossy * atten;
			if (halfway) {
				out.glossy = out.glossy + vec3<f32>((*s).coat * cam_schlick(0.04, vdoth) * cam_ggx(s, (*s).coat_alpha, 0.0, n, v, l, h, ndotl, ndotv, ndoth));
			}
		}
	}
	return out;
}

// cam_ggx is the GGX distribution times visibility of render3d.EvaluatePBR.
fn cam_ggx(s: ptr<function, CamVertex>, a: f32, aniso: f32, n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, h: vec3<f32>, ndotl: f32, ndotv: f32, ndoth: f32) -> f32 {
	if (CAM_LAYERED && aniso != 0.0) {
		let ab = cam_aniso_alphas(a, aniso);
		let t = (*s).tangent;
		let b = cross(n, t);
		let a2 = ab.x * ab.y;
		let f = vec3<f32>(ab.y * dot(t, h), ab.x * dot(b, h), a2 * ndoth);
		let w2 = a2 / max(dot(f, f), 1e-12);
		let gv = ndotl * length(vec3<f32>(ab.x * dot(t, v), ab.y * dot(b, v), ndotv));
		let gl = ndotv * length(vec3<f32>(ab.x * dot(t, l), ab.y * dot(b, l), ndotl));
		return (a2 * w2 * w2 * RQ_INV_PI) * (0.5 / max(gv + gl, 1e-6));
	}
	let a2 = a * a;
	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let gv = ndotl * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
	let gl = ndotv * sqrt(ndotl * ndotl * (1.0 - a2) + a2);
	return (a2 / (RQ_PI * denom * denom)) * (0.5 / max(gv + gl, 1e-6));
}

fn cam_aniso_alphas(a: f32, aniso: f32) -> vec2<f32> {
	let k = min(abs(aniso), 1.0);
	let wide = mix(a, 1.0, k * k);
	if (aniso >= 0.0) {
		return vec2<f32>(wide, a);
	}
	return vec2<f32>(a, wide);
}

fn cam_ggx_reflect_pdf(ndoth: f32, ndotv: f32, alpha: f32) -> f32 {
	let a2 = alpha * alpha;
	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d = a2 / (RQ_PI * denom * denom);
	let nv = max(ndotv, 1e-4);
	return d * 0.5 / (nv + sqrt(a2 + (1.0 - a2) * nv * nv));
}

// cam_glossy_pdf is the density with which the specular and clearcoat lobes with probabilities p reflect v toward l.
fn cam_glossy_pdf(s: ptr<function, CamVertex>, p: CamProbs, n: vec3<f32>, v: vec3<f32>, l: vec3<f32>) -> f32 {
	let ndotv = dot(n, v);
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (!(h_len2 > 1e-12)) {
		return 0.0;
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(n, h), 0.0);
	var pdf = 0.0;
	if (CAM_LAYERED && (*s).aniso != 0.0) {
		let ab = cam_aniso_alphas((*s).alpha, (*s).aniso);
		let t = (*s).tangent;
		let b = cross(n, t);
		let x = dot(h, t) / ab.x;
		let y = dot(h, b) / ab.y;
		let q = x * x + y * y + ndoth * ndoth;
		let d = 1.0 / (RQ_PI * ab.x * ab.y * q * q);
		pdf = p.spec * d / (2.0 * (ndotv + length(vec3<f32>(dot(v, t) * ab.x, dot(v, b) * ab.y, ndotv))));
	} else {
		pdf = p.spec * cam_ggx_reflect_pdf(ndoth, ndotv, (*s).alpha);
	}
	if (CAM_LAYERED && p.coat > 0.0) {
		pdf = pdf + p.coat * cam_ggx_reflect_pdf(ndoth, ndotv, (*s).coat_alpha);
	}
	return pdf;
}

fn cam_visible_normal(n: vec3<f32>, v: vec3<f32>, t: vec3<f32>, b: vec3<f32>, at: f32, ab: f32, u1: f32, u2: f32) -> vec3<f32> {
	let lv = vec3<f32>(dot(v, t), dot(v, b), dot(v, n));
	let vh = safe_norm(vec3<f32>(at * lv.x, ab * lv.y, lv.z), vec3<f32>(0.0, 0.0, 1.0));
	let lensq = vh.x * vh.x + vh.y * vh.y;
	var t1 = vec3<f32>(1.0, 0.0, 0.0);
	if (lensq > 1e-12) {
		let inv_l = 1.0 / sqrt(lensq);
		t1 = vec3<f32>(-vh.y * inv_l, vh.x * inv_l, 0.0);
	}
	let t2 = cross(vh, t1);
	let r = sqrt(max(u1, 0.0));
	let phi = 2.0 * RQ_PI * u2;
	let p1 = r * cos(phi);
	var p2 = r * sin(phi);
	let s = 0.5 * (1.0 + vh.z);
	p2 = (1.0 - s) * sqrt(max(1.0 - p1 * p1, 0.0)) + s * p2;
	let nh = t1 * p1 + t2 * p2 + vh * sqrt(max(1.0 - p1 * p1 - p2 * p2, 0.0));
	let ne = safe_norm(vec3<f32>(at * nh.x, ab * nh.y, max(nh.z, 1e-6)), vec3<f32>(0.0, 0.0, 1.0));
	return safe_norm(t * ne.x + b * ne.y + n * ne.z, n);
}

fn cam_visible_normal_iso(n: vec3<f32>, v: vec3<f32>, alpha: f32, u1: f32, u2: f32) -> vec3<f32> {
	let basis = build_basis(n);
	return cam_visible_normal(n, v, basis[0], basis[1], alpha, alpha, u1, u2);
}

// cam_sample_glossy reflects v off a microfacet of the specular lobe, or with coat of the clearcoat.
fn cam_sample_glossy(s: ptr<function, CamVertex>, n: vec3<f32>, v: vec3<f32>, coat: bool, u1: f32, u2: f32) -> vec3<f32> {
	var h: vec3<f32>;
	if (CAM_LAYERED && !coat && (*s).aniso != 0.0) {
		let ab = cam_aniso_alphas((*s).alpha, (*s).aniso);
		h = cam_visible_normal(n, v, (*s).tangent, cross(n, (*s).tangent), ab.x, ab.y, u1, u2);
	} else if (CAM_LAYERED && coat) {
		h = cam_visible_normal_iso(n, v, (*s).coat_alpha, u1, u2);
	} else {
		h = cam_visible_normal_iso(n, v, (*s).alpha, u1, u2);
	}
	return safe_norm(h * (2.0 * dot(v, h)) - v, n);
}

// ---- Normal-mapped vertices: see microsurface ----

// cam_bend gives s the normal-mapped normal wp: a microsurface, or where that model does not apply the normal bent until its reflection clears the triangle.
fn cam_bend(s: ptr<function, CamVertex>, wp: vec3<f32>) {
	let ng = (*s).n;
	let v = (*s).v;
	let cos_p = dot(wp, ng);
	let x = wp - ng * cos_p;
	let sin_p = length(x);
	var layered_diffuse = false;
	if (CAM_LAYERED) {
		layered_diffuse = cam_max3((*s).sheen.xyz) > 0.0 || (*s).ss_amount > 0.0;
	}
	let nd = cam_valid_reflection((*s).fn_v, v, wp);
	if (layered_diffuse || !(cos_p > 0.02) || !(dot(v, ng) > 0.0) || !(sin_p > 1e-6)) {
		(*s).n = nd;
		return;
	}
	(*s).micro = true;
	(*s).wp = wp;
	(*s).wt = x * (-1.0 / sin_p);
	(*s).cos_p = cos_p;
	(*s).tan_p = sin_p / cos_p;
	(*s).nd = nd;
	(*s).vt = cam_mirror(s, v);
	let area = cam_facet_areas(s, v);
	if (area.x + area.y > 0.0) {
		(*s).share = area.x / (area.x + area.y);
	}
	(*s).p_diffuse = cam_probs(s, dot(nd, v)).diffuse;
	(*s).pr = cam_probs(s, dot(wp, v));
	(*s).pt = cam_probs(s, dot(wp, (*s).vt));
}

fn cam_mirror(s: ptr<function, CamVertex>, w: vec3<f32>) -> vec3<f32> {
	return w - (*s).wt * (2.0 * dot(w, (*s).wt));
}

fn cam_facet_areas(s: ptr<function, CamVertex>, w: vec3<f32>) -> vec2<f32> {
	return vec2<f32>(max(dot(w, (*s).wp), 0.0) / (*s).cos_p, max(dot(w, (*s).wt), 0.0) * (*s).tan_p);
}

fn cam_escapes(s: ptr<function, CamVertex>, w: vec3<f32>) -> f32 {
	let z = dot(w, (*s).n);
	if (dot(w, (*s).wp) <= 0.0 || z <= 0.0) {
		return 0.0;
	}
	let area = cam_facet_areas(s, w);
	return min(1.0, z / (area.x + area.y));
}

// CamExits is how light from l reaches the perturbed facet: directly, or from lt by way of the tangent facet.
struct CamExits {
	lt: vec3<f32>,
	direct: f32,
	trapped: f32,
}

fn cam_exits(s: ptr<function, CamVertex>, l: vec3<f32>) -> CamExits {
	var e: CamExits;
	e.direct = cam_escapes(s, l);
	if (dot(l, (*s).wt) > 0.0) {
		e.lt = cam_mirror(s, l);
		e.trapped = 1.0 - cam_escapes(s, e.lt);
	}
	return e;
}

fn cam_glossy_share(p: CamProbs) -> f32 {
	return p.spec + p.coat + p.trans;
}

// cam_facet_light is what the perturbed facet reflects from l toward vi, cosine included, over both ways light reaches it.
fn cam_facet_light(s: ptr<function, CamVertex>, vi: vec3<f32>, l: vec3<f32>, e: CamExits) -> vec3<f32> {
	var sum = vec3<f32>(0.0);
	let c = dot((*s).wp, l);
	if (e.direct > 0.0 && c > 0.0) {
		sum = cam_lobes(s, (*s).wp, vi, l).glossy * (c * e.direct);
	}
	let ct = dot((*s).wp, e.lt);
	if (e.trapped > 0.0 && ct > 0.0) {
		sum = sum + cam_lobes(s, (*s).wp, vi, e.lt).glossy * (ct * e.trapped);
	}
	return sum;
}

fn cam_facet_pdf(s: ptr<function, CamVertex>, p: CamProbs, vi: vec3<f32>, l: vec3<f32>, e: CamExits) -> f32 {
	let g = cam_glossy_share(p);
	if (!(g > 0.0) || dot((*s).wp, vi) <= 0.0) {
		return 0.0;
	}
	var pdf = 0.0;
	if (e.direct > 0.0 && dot((*s).wp, l) > 0.0) {
		pdf = cam_glossy_pdf(s, p, (*s).wp, vi, l) * e.direct;
	}
	if (e.trapped > 0.0 && dot((*s).wp, e.lt) > 0.0) {
		pdf = pdf + cam_glossy_pdf(s, p, (*s).wp, vi, e.lt) * e.trapped;
	}
	return pdf / g;
}

// cam_over is terminator.over.
fn cam_over(s: ptr<function, CamVertex>, l: vec3<f32>) -> bool {
	return rq_over((*s).edge, (*s).n, (*s).fn_v, l);
}

// cam_micro_eval is microsurface.evalCos and, for light no sampled direction can reach, one random walk of the paths that reflect downward off the perturbed facet first (walk and walkEvalCos).
fn cam_micro_eval(s: ptr<function, CamVertex>, l: vec3<f32>, whole: bool, rng: ptr<function, u32>) -> vec3<f32> {
	var sum = vec3<f32>(0.0);
	let c = dot((*s).nd, l);
	if (c > 0.0 && cam_over(s, l)) {
		sum = cam_lobes(s, (*s).nd, (*s).v, l).diffuse * c;
	}
	if (CAM_GUIDES || CAM_SPLIT_SKY) {
		(*s).shown_diffuse = sum;
	}
	let e = cam_exits(s, l);
	if (!(e.direct > 0.0 || e.trapped > 0.0)) {
		return sum;
	}
	if ((*s).share > 0.0) {
		sum = sum + cam_facet_light(s, (*s).v, l, e) * (*s).share;
	}
	if ((*s).share < 1.0) {
		sum = sum + cam_facet_light(s, (*s).vt, l, e) * (1.0 - (*s).share);
	}
	if (!whole) {
		return sum;
	}
	var vi = (*s).v;
	var p = (*s).pr;
	if (rng_f32(rng) >= (*s).share) {
		vi = (*s).vt;
		p = (*s).pt;
	}
	var w = vec3<f32>(1.0);
	for (var i = 0u; i < 15u; i = i + 1u) {
		let step = cam_facet_step(s, p, vi, rng);
		if (!step.ok || step.up || step.refract) {
			break;
		}
		w = w * step.weight;
		vi = step.dir;
		if ((w.x < 1e-4 && w.y < 1e-4 && w.z < 1e-4) || !(dot((*s).wp, vi) > 0.0)) {
			break;
		}
		sum = sum + w * cam_facet_light(s, vi, l, e);
		p = cam_probs(s, dot((*s).wp, vi));
	}
	return sum;
}

fn cam_micro_pdf(s: ptr<function, CamVertex>, l: vec3<f32>) -> f32 {
	let e = cam_exits(s, l);
	var glossy = 0.0;
	if ((*s).share > 0.0) {
		glossy = cam_facet_pdf(s, (*s).pr, (*s).v, l, e) * (*s).share;
	}
	if ((*s).share < 1.0) {
		glossy = glossy + cam_facet_pdf(s, (*s).pt, (*s).vt, l, e) * (1.0 - (*s).share);
	}
	var diffuse = 0.0;
	let c = dot((*s).nd, l);
	if (c > 0.0 && cam_over(s, l)) {
		diffuse = c * RQ_INV_PI;
	}
	return (*s).p_diffuse * diffuse + (1.0 - (*s).p_diffuse) * glossy;
}

// CamStep is one scattering off the perturbed facet: up leaves it above the surface toward dir, refract goes through it along microfacet normal dir, and otherwise dir is the direction the facet is lit from next, after the tangent facet sent the light back.
struct CamStep {
	dir: vec3<f32>,
	weight: vec3<f32>,
	ok: bool,
	up: bool,
	refract: bool,
}

fn cam_facet_step(s: ptr<function, CamVertex>, p: CamProbs, vi: vec3<f32>, rng: ptr<function, u32>) -> CamStep {
	var r: CamStep;
	let g = cam_glossy_share(p);
	if (!(g > 0.0)) {
		return r;
	}
	let u = rng_f32(rng) * g;
	let u1 = rng_f32(rng);
	let u2 = rng_f32(rng);
	let wp = (*s).wp;
	if (u < p.trans) {
		r.dir = cam_visible_normal_iso(wp, vi, (*s).alpha, u1, u2);
		r.weight = vec3<f32>(g / p.trans);
		r.ok = true;
		r.refract = true;
		return r;
	}
	let l = cam_sample_glossy(s, wp, vi, u - p.trans >= p.spec, u1, u2);
	let c = dot(wp, l);
	let pdf = cam_glossy_pdf(s, p, wp, vi, l);
	if (c <= 0.0 || !(pdf > 0.0)) {
		return r;
	}
	r.weight = cam_lobes(s, wp, vi, l).glossy * (c * g / pdf);
	r.up = dot(l, (*s).n) > 0.0;
	r.ok = true;
	r.dir = l;
	if (!r.up) {
		r.ok = dot(l, (*s).wt) < 0.0;
		r.dir = -cam_mirror(s, l);
	}
	return r;
}

// ---- The BSDF at a vertex ----

// cam_eval_cos is all the light s sends toward its viewer per unit radiance from l, cosine included. whole asks a microsurface for the light its random walk reflects too.
fn cam_eval_cos(s: ptr<function, CamVertex>, l: vec3<f32>, whole: bool, rng: ptr<function, u32>) -> vec3<f32> {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return cam_micro_eval(s, l, whole, rng);
	}
	let ndotl = dot((*s).n, l);
	var f = vec3<f32>(0.0);
	if (ndotl > 0.0 && cam_over(s, l)) {
		let b = cam_lobes(s, (*s).n, (*s).v, l);
		f = (b.diffuse + b.glossy) * ndotl;
		if (CAM_GUIDES) {
			(*s).shown_diffuse = b.diffuse * ndotl;
		}
	} else if (CAM_GUIDES) {
		(*s).shown_diffuse = f;
	}
	if (CAM_LAYERED && (*s).pr.sub > 0.0) {
		if ((*s).ss_wrap >= 0.0 || (ndotl < 0.0 && dot(l, (*s).fn_v) < 0.0)) {
			let sub = (*s).ss * (material_subsurface_term(ndotl, (*s).ss_wrap) * RQ_INV_PI);
			f = f + sub;
			if (CAM_GUIDES) {
				(*s).shown_diffuse = (*s).shown_diffuse + sub;
			}
		}
	}
	return f;
}

fn cam_pdf(s: ptr<function, CamVertex>, l: vec3<f32>) -> f32 {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return cam_micro_pdf(s, l);
	}
	let ndotl = dot((*s).n, l);
	var pdf = 0.0;
	if (ndotl > 0.0 && dot((*s).n, (*s).v) > 0.0) {
		pdf = (*s).pr.diffuse * ndotl * RQ_INV_PI + cam_glossy_pdf(s, (*s).pr, (*s).n, (*s).v, l);
	}
	if (CAM_LAYERED && (*s).pr.sub > 0.0) {
		pdf = pdf + (*s).pr.sub * material_subsurface_term(ndotl, (*s).ss_wrap) * RQ_INV_PI;
	}
	return pdf;
}

// cam_catches reports whether some lobe of s may reflect light from l.
fn cam_catches(s: ptr<function, CamVertex>, l: vec3<f32>) -> bool {
	let side = dot(l, (*s).fn_v);
	var c = dot((*s).n, l);
	if (CAM_NORMAL_MAPS && (*s).micro) {
		c = max(c, dot((*s).nd, l));
	}
	if (c > 0.0 && cam_over(s, l)) {
		return true;
	}
	if (CAM_LAYERED && (*s).pr.sub > 0.0) {
		let w = (*s).ss_wrap;
		return (w >= 0.0 && c > -w) || (w < 0.0 && c < 0.0 && side < 0.0);
	}
	return false;
}

// cam_leave returns pos moved off the surface to the side l leaves on.
fn cam_leave(s: ptr<function, CamVertex>, pos: vec3<f32>, l: vec3<f32>) -> vec3<f32> {
	return pos + (*s).fn_v * select((*s).bias, -(*s).bias, dot(l, (*s).fn_v) < 0.0);
}

// cam_start is surface.shadowRay, and with no limit surface.settle.
fn cam_start(s: ptr<function, CamVertex>, pos: vec3<f32>, l: vec3<f32>, limit: f32) -> RQStart {
	let bias = (*s).bias;
	if (rq_rises((*s).edge, (*s).n, (*s).fn_v, l, bias)) {
		if ((*s).edge.way == 0) {
			let h = length((*s).edge.lift);
			(*s).edge.way = -1;
			if (h > 0.0) {
				if (!cam_occluded(pos + (*s).fn_v * bias, (*s).edge.lift / h, 0.0, h, CAM_MASK_SHADOW)) {
					(*s).edge.way = 1;
				}
			}
		}
		if ((*s).edge.way > 0) {
			return rq_lifted((*s).edge, pos, (*s).fn_v, l, bias, limit);
		}
		if (dot(l, (*s).fn_v) <= 0.0) {
			var hidden: RQStart;
			return hidden;
		}
	}
	var r: RQStart;
	r.orig = cam_leave(s, pos, l);
	r.dir = l;
	r.start = rq_close_bias(bias);
	r.limit = limit;
	r.ok = true;
	return r;
}

struct CamScatter {
	dir: vec3<f32>,
	weight: vec3<f32>,
	pdf: f32, // 0 for a direction light sampling could not have produced
	diffuse: bool,
	ok: bool,
	share: vec3<f32>, // how much of the light arriving along dir the diffuse, sheen and subsurface lobes scatter, with CAM_GUIDES
}

fn cam_share(part: vec3<f32>, whole: vec3<f32>) -> vec3<f32> {
	return clamp(part / max(whole, vec3<f32>(1e-20)), vec3<f32>(0.0), vec3<f32>(1.0));
}

fn cam_refract(v: vec3<f32>, h: vec3<f32>, eta: f32) -> vec3<f32> {
	let cos_i = dot(v, h);
	let sin2_t = eta * eta * max(1.0 - cos_i * cos_i, 0.0);
	if (!(sin2_t < 1.0)) {
		return vec3<f32>(0.0);
	}
	return safe_norm(v * -eta + h * (eta * cos_i - sqrt(1.0 - sin2_t)), vec3<f32>(0.0));
}

fn cam_smith_g1(ndotx: f32, alpha: f32) -> f32 {
	let c = max(ndotx, 1e-6);
	let a2 = alpha * alpha;
	return 2.0 * c / (c + sqrt(a2 + (1.0 - a2) * c * c));
}

// cam_transmitted is surface.transmissionWeight times the masking of the refracted direction l at normal n.
fn cam_transmitted(s: ptr<function, CamVertex>, n: vec3<f32>, v: vec3<f32>, h: vec3<f32>, l: vec3<f32>, coat_atten: f32) -> vec3<f32> {
	let f = cam_fresnel(s, clamp(dot(v, h), 0.0, 1.0));
	return (vec3<f32>(1.0) - f.taken) * (*s).base * ((1.0 - (*s).metallic) * (*s).trans * coat_atten * cam_smith_g1(-dot(n, l), (*s).alpha));
}

fn cam_effective_ior(ior: f32) -> f32 {
	return select(1.5, ior, ior > 0.0);
}

// cam_scatter samples the direction a path leaves s in.
fn cam_scatter(s: ptr<function, CamVertex>, rng: ptr<function, u32>) -> CamScatter {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return cam_micro_scatter(s, rng);
	}
	var r: CamScatter;
	let p = (*s).pr;
	let n = (*s).n;
	let v = (*s).v;
	cam_open(CAM_SET_BSDF, 3u);
	let u0 = rng_f32(rng);
	let u1 = rng_f32(rng);
	let u2 = rng_f32(rng);
	if (p.diffuse + p.spec + p.coat + p.trans + p.sub <= 0.0) {
		return r;
	}
	if (CAM_GLASS && u0 < p.trans) {
		let h = cam_visible_normal_iso(n, v, (*s).alpha, u1, u2);
		r.dir = cam_refract(v, h, 1.0 / cam_effective_ior((*s).ior));
		r.ok = dot(r.dir, (*s).fn_v) < 0.0;
		r.weight = cam_transmitted(s, n, v, h, r.dir, p.coat_atten) / p.trans;
		return r;
	}
	var u = u0 - p.trans;
	if (CAM_LAYERED && u < p.sub) {
		r.dir = cam_sample_sub(n, (*s).ss_wrap, u1, u2);
		r.diffuse = true;
	} else {
		u = u - p.sub;
		if (u < p.diffuse) {
			r.dir = sample_cosine_hemi(n, u1, u2);
			r.diffuse = true;
		} else {
			r.dir = cam_sample_glossy(s, n, v, p.coat > 0.0 && u - p.diffuse >= p.spec, u1, u2);
		}
	}
	if (!(CAM_LAYERED && p.sub > 0.0) && (dot(n, r.dir) <= 0.0 || !cam_over(s, r.dir))) {
		return r;
	}
	r.pdf = cam_pdf(s, r.dir);
	let f = cam_eval_cos(s, r.dir, false, rng);
	r.weight = f * ((*s).occlusion / max(r.pdf, 1e-30));
	if (CAM_GUIDES) {
		r.share = cam_share((*s).shown_diffuse, f);
	}
	r.ok = r.pdf > 0.0;
	return r;
}

fn cam_sample_sub(n: vec3<f32>, wrap: f32, u1: f32, u2: f32) -> vec3<f32> {
	if (wrap < 0.0) {
		return sample_cosine_hemi(-n, u1, u2);
	}
	let mu = (1.0 + wrap) * sqrt(max(u1, 0.0)) - wrap;
	let sin_t = sqrt(max(1.0 - mu * mu, 0.0));
	let phi = 2.0 * RQ_PI * u2;
	let basis = build_basis(n);
	return safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + n * mu, n);
}

// cam_micro_scatter is microsurface.sample.
fn cam_micro_scatter(s: ptr<function, CamVertex>, rng: ptr<function, u32>) -> CamScatter {
	var r: CamScatter;
	let fn_v = (*s).fn_v;
	cam_open(CAM_SET_BSDF, 3u);
	if (rng_f32(rng) < (*s).p_diffuse) {
		let u1 = rng_f32(rng);
		let u2 = rng_f32(rng);
		r.dir = sample_cosine_hemi((*s).nd, u1, u2);
		r.diffuse = true;
		r.share = vec3<f32>(1.0);
		r.ok = dot((*s).nd, r.dir) > 0.0 && cam_over(s, r.dir);
		if (r.ok) {
			r.pdf = cam_micro_pdf(s, r.dir);
			r.weight = cam_lobes(s, (*s).nd, (*s).v, r.dir).diffuse * (RQ_PI / (*s).p_diffuse * (*s).occlusion);
		}
		return r;
	}
	var vi = (*s).v;
	var p = (*s).pr;
	if (rng_f32(rng) >= (*s).share) {
		vi = (*s).vt;
		p = (*s).pt;
	}
	cam_open(CAM_SET_GLOSSY, 3u);
	var w = vec3<f32>(1.0 / (1.0 - (*s).p_diffuse));
	for (var i = 0u; i < 16u; i = i + 1u) {
		let step = cam_facet_step(s, p, vi, rng);
		if (!step.ok) {
			return r;
		}
		w = w * step.weight;
		if (step.refract) {
			let l = cam_refract(vi, step.dir, 1.0 / cam_effective_ior((*s).ior));
			r.ok = CAM_GLASS && dot(l, fn_v) < 0.0 && dot(l, (*s).n) < 0.0;
			r.dir = l;
			r.weight = w * cam_transmitted(s, (*s).wp, vi, step.dir, l, p.coat_atten);
			return r;
		}
		if (step.up) {
			var l = step.dir;
			if (rng_f32(rng) >= cam_escapes(s, l)) {
				if (dot(l, (*s).wt) >= 0.0) {
					return r;
				}
				l = cam_mirror(s, l);
			}
			r.dir = l;
			r.weight = w * (*s).occlusion;
			r.ok = cam_over(s, l);
			if (i == 0u) {
				r.pdf = cam_micro_pdf(s, l);
				r.ok = r.ok && r.pdf > 0.0 && cam_finite(r.pdf);
			}
			return r;
		}
		vi = step.dir;
		if ((w.x < 1e-4 && w.y < 1e-4 && w.z < 1e-4) || !(dot((*s).wp, vi) > 0.0)) {
			return r;
		}
		p = cam_probs(s, dot((*s).wp, vi));
	}
	return r;
}

// ---- Glass from the inside ----

fn cam_fresnel_dielectric(cos_i: f32, eta: f32) -> f32 {
	let c = clamp(cos_i, 0.0, 1.0);
	let sin2_t = max(1.0 - c * c, 0.0) / (eta * eta);
	if (!(sin2_t < 1.0)) {
		return 1.0;
	}
	let cos_t = sqrt(1.0 - sin2_t);
	let rs = (c - eta * cos_t) / (c + eta * cos_t);
	let rp = (eta * c - cos_t) / (eta * c + cos_t);
	return clamp(0.5 * (rs * rs + rp * rp), 0.0, 1.0);
}

// cam_leave_solid crosses, or reflects off, the inner side of a transmissive solid of material em at pos: ior is the solid's, and the returned pdf is 0 as neither direction could come from light sampling. offset is the side of the triangle the ray goes on from.
fn cam_leave_solid(em: u32, uv: ptr<function, CamUV>, n: vec3<f32>, fn_v: vec3<f32>, v: vec3<f32>, alpha: f32, rng: ptr<function, u32>) -> CamScatter {
	var r: CamScatter;
	let ior_raw = bitcast<f32>(materials_aux[em].y);
	let ior = cam_effective_ior(ior_raw);
	cam_open(CAM_SET_BSDF, 2u);
	let u1 = rng_f32(rng);
	let u2 = rng_f32(rng);
	let h = cam_visible_normal_iso(n, v, alpha, u1, u2);
	let cos_i = dot(v, h);
	var reflects = cam_fresnel_dielectric(cos_i, 1.0 / ior);
	r.weight = vec3<f32>(1.0);
	var spec = bitcast<vec4<f32>>(materials_aux[em + 3u]);
	let film = cam_film(em, uv);
	if (reflects < 1.0 && (film.x > 0.0 || spec.w != 1.0 || any(spec.xyz != vec3<f32>(1.0)) || cam_map_present(em + CAM_MAP_SPECULAR) || cam_map_present(em + CAM_MAP_SPECULAR_COLOR))) {
		if (cam_map_present(em + CAM_MAP_SPECULAR)) {
			spec.w = spec.w * cam_map(em + CAM_MAP_SPECULAR, uv, false).w;
		}
		if (cam_map_present(em + CAM_MAP_SPECULAR_COLOR)) {
			spec = vec4<f32>(spec.xyz * cam_map(em + CAM_MAP_SPECULAR_COLOR, uv, true).xyz, spec.w);
		}
		let f0 = cam_dielectric_f0(ior);
		var t = 1.0;
		if (f0 < 1.0) {
			t = clamp((reflects - f0) / (1.0 - f0), 0.0, 1.0);
		}
		let d = min(vec3<f32>(f0) * spec.xyz, vec3<f32>(1.0));
		var refl = (d + (vec3<f32>(1.0) - d) * t) * spec.w;
		if (film.x > 0.0) {
			let outside = sqrt(max(1.0 - (1.0 - cos_i * cos_i) * ior * ior, 0.0));
			refl = mix(refl, specular_film_reflectance(specular_film_at(outside, film.y, film.z), d * spec.w), film.x);
		}
		reflects = cam_max3(refl);
		if (reflects > 0.0) {
			r.weight = refl / reflects;
		}
	}
	cam_open(CAM_SET_FRESNEL, 1u);
	if (rng_f32(rng) < reflects) {
		r.dir = safe_norm(h * (2.0 * cos_i) - v, n);
		r.ok = dot(r.dir, fn_v) > 0.0;
	} else {
		r.weight = vec3<f32>(1.0);
		r.dir = cam_refract(v, h, ior);
		r.ok = dot(r.dir, fn_v) < 0.0;
	}
	r.weight = r.weight * cam_smith_g1(abs(dot(n, r.dir)), alpha);
	return r;
}

// ---- Lights ----

// sample_area_light is sampleAreaLight: a point of area light l, whose Spread is not narrowed, uniform over its shape.
fn sample_area_light(l: RQLight, pos: vec3<f32>, rng: ptr<function, u32>) -> ShapedSample {
	var res: ShapedSample;
	let u = 2.0 * rng_f32(rng) - 1.0;
	let v = 2.0 * rng_f32(rng) - 1.0;
	let w = l.spot_area.z;
	let h = l.spot_area.w;
	let dir = l.dir_intensity.xyz;
	let rel = pos - l.pos_kind.xyz;
	let height = dot(rel, dir);
	if (w <= 0.0 || h <= 0.0 || height <= 0.0) {
		return res;
	}
	let right = l.right_shape.xyz;
	let up = cross(right, dir);
	let half_size = vec2<f32>(0.5 * w, 0.5 * h);
	let is_disk = l.right_shape.w > 0.5;
	var win = 1.0;
	if (l.color_range.w > 0.0) {
		let at = vec2<f32>(dot(rel, right), dot(rel, up));
		win = range_window(length(vec3<f32>(area_closest(at, half_size, is_disk) - at, height)), l.color_range.w);
		if (win <= 0.0) {
			return res;
		}
	}
	let p = area_point(u, v, half_size, is_disk);
	let delta = right * p.x + up * p.y - rel;
	let dist_sq = dot(delta, delta);
	if (dist_sq <= 1e-12) {
		return res;
	}
	res.dist = sqrt(dist_sq);
	res.to_light = delta / res.dist;
	let cos_emit = -dot(dir, res.to_light);
	if (cos_emit <= 0.0) {
		return res;
	}
	res.weight = vec3<f32>(win * cos_emit / max(dist_sq, 1e-4));
	res.pdf = dist_sq / (w * h * select(1.0, 0.25 * RQ_PI, is_disk) * cos_emit);
	return res;
}

// spread_region_area is the area of the box around the part of area light l, whose Spread is narrowed, that can light a point at at and height over its plane, or 0.
fn spread_region_area(l: RQLight, at: vec2<f32>, height: f32, half_size: vec2<f32>) -> f32 {
	let reach = min(height * l.cookie_meta.y, 1e18);
	let size = min(at + vec2<f32>(reach), half_size) - max(at - vec2<f32>(reach), -half_size);
	if (!(size.x > 0.0) || !(size.y > 0.0)) {
		return 0.0;
	}
	return size.x * size.y;
}

// cam_lights_along is areaLightsAlong and shapedLightsAlong: the lights of finite size a sampled ray reaches before t_max, weighted against light sampling when bsdf_pdf is the density it was sampled with.
fn cam_lights_along(orig: vec3<f32>, dir: vec3<f32>, t_max: f32, bsdf_pdf: f32) -> vec3<f32> {
	var total = vec3<f32>(0.0);
	let n_lights = params.counts.w;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind == 1u || kind == 2u) {
			let radius = l.spot_area.w;
			if (!(radius > 0.0)) {
				continue;
			}
			let to_center = l.pos_kind.xyz - orig;
			let dist_sq = dot(to_center, to_center);
			let along = dot(to_center, dir);
			let miss = to_center - dir * along;
			let inside = dist_sq <= radius * radius;
			let r = select(max(radius, 1e-6 * sqrt(dist_sq)), radius, inside);
			let half_sq = r * r - dot(miss, miss);
			if (half_sq < 0.0 || (!inside && along <= 0.0)) {
				continue;
			}
			let t = along + select(-sqrt(half_sq), sqrt(half_sq), inside);
			if (!(t > 0.0) || t >= t_max) {
				continue;
			}
			let view = view_sphere_light(l, orig);
			if (!view.lit) {
				continue;
			}
			var w = 1.0;
			if (bsdf_pdf > 0.0) {
				w = cam_power_heuristic(bsdf_pdf, 1.0 / (2.0 * RQ_PI * view.one_minus_cos));
			}
			total = total + l.color_range.xyz * view.weight * (intensity * w / (RQ_PI * view.radius * view.radius));
			continue;
		}
		if (kind != 3u) {
			continue;
		}
		let w = l.spot_area.z;
		let h = l.spot_area.w;
		let ldir = l.dir_intensity.xyz;
		let cos_emit = -dot(ldir, dir);
		if (w <= 0.0 || h <= 0.0 || cos_emit <= 1e-6) {
			continue;
		}
		let rel = orig - l.pos_kind.xyz;
		let height = dot(rel, ldir);
		let t = height / cos_emit;
		if (!(t > 0.0) || t >= t_max) {
			continue;
		}
		let right = l.right_shape.xyz;
		let up = cross(right, ldir);
		let at = vec2<f32>(dot(rel, right), dot(rel, up));
		let p = at + vec2<f32>(dot(dir, right), dot(dir, up)) * t;
		let half_size = vec2<f32>(0.5 * w, 0.5 * h);
		let is_disk = l.right_shape.w > 0.5;
		if (is_disk) {
			let q = p / half_size;
			if (dot(q, q) > 1.0) {
				continue;
			}
		} else if (abs(p.x) > half_size.x || abs(p.y) > half_size.y) {
			continue;
		}
		let area = w * h * select(1.0, 0.25 * RQ_PI, is_disk);
		var region = area;
		if (l.cookie_meta.z > 0.0) {
			if (cos_emit < l.cookie_meta.z) {
				continue;
			}
			region = min(area, spread_region_area(l, at, height, half_size));
			if (!(region > 0.0)) {
				continue;
			}
		}
		var win = 1.0;
		if (l.color_range.w > 0.0) {
			win = range_window(length(vec3<f32>(area_closest(at, half_size, is_disk) - at, height)), l.color_range.w);
		}
		var mis_w = 1.0;
		if (bsdf_pdf > 0.0) {
			mis_w = cam_power_heuristic(bsdf_pdf, (t * t) / (region * cos_emit));
		}
		total = total + l.color_range.xyz * (intensity / area * win * mis_w);
	}
	return total;
}

// cam_direct_light is directLight: every light and one point of the emissive surfaces, weighted against the direction the path goes on in when mis is set.
fn cam_direct_light(pos: vec3<f32>, s: ptr<function, CamVertex>, mis: bool, rng: ptr<function, u32>) -> vec3<f32> {
	var total = vec3<f32>(0.0);
	let n_lights = params.counts.w;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		// weight is the irradiance on a surface facing the light over the density pdf it was sampled with, which stays 0 for a light no sampled direction can hit.
		var to_light = vec3<f32>(0.0);
		var weight = vec3<f32>(1.0);
		var limit = 1e20;
		var pdf = 0.0;
		if (kind == 0u) {
			to_light = -l.dir_intensity.xyz;
			if (l.spot_area.z > 0.0) {
				cam_open(CAM_SET_LIGHT + i, 2u);
				let u1 = rng_f32(rng);
				let u2 = rng_f32(rng);
				let axis = to_light;
				let cos_max = cos(0.5 * min(l.spot_area.z, RQ_PI));
				let cos_t = 1.0 - u1 * (1.0 - cos_max);
				let sin_t = sqrt(max(1.0 - cos_t * cos_t, 0.0));
				let phi = 2.0 * RQ_PI * u2;
				let basis = build_basis(axis);
				to_light = safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + axis * cos_t, axis);
			}
		} else if (kind == 3u || l.spot_area.w > 0.0) {
			var g: ShapedSample;
			cam_open(CAM_SET_LIGHT + i, 2u);
			if (kind != 3u) {
				g = sample_sphere_light(l, pos, rng);
			} else if (l.cookie_meta.z > 0.0) {
				g = sample_spread_light(l, pos, rng);
			} else {
				g = sample_area_light(l, pos, rng);
			}
			to_light = g.to_light;
			weight = g.weight;
			pdf = g.pdf;
			limit = rq_shadow_reach(g.dist, (*s).bias);
		} else {
			let delta = l.pos_kind.xyz - pos;
			let dist_sq = dot(delta, delta);
			if (dist_sq <= 1e-12) {
				continue;
			}
			let dist = sqrt(dist_sq);
			to_light = delta / dist;
			weight = vec3<f32>(point_atten(dist_sq, l.color_range.w));
			if (kind == 2u) {
				let cone = clamp(dot(-l.dir_intensity.xyz, to_light) * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
				weight = weight * eval_spot_cookie(l, pos) * (cone * cone);
			}
			limit = rq_shadow_reach(dist, (*s).bias);
		}
		if (!(weight.x > 0.0 || weight.y > 0.0 || weight.z > 0.0) || !cam_catches(s, to_light)) {
			continue;
		}
		let shadow = cam_start(s, pos, to_light, limit);
		if (!shadow.ok || cam_occluded(shadow.orig, shadow.dir, shadow.start, shadow.limit, CAM_MASK_SHADOW)) {
			continue;
		}
		var w = 1.0;
		if (mis && pdf > 0.0) {
			w = cam_power_heuristic(pdf, cam_pdf(s, to_light));
		}
		total = total + cam_eval_cos(s, to_light, !mis || pdf <= 0.0, rng) * l.color_range.xyz * weight * (intensity * w);
		if (CAM_GUIDES) {
			(*s).direct_diffuse = (*s).direct_diffuse + (*s).shown_diffuse * l.color_range.xyz * weight * (intensity * w);
		}
	}

	let em_count = params.extra.x;
	if (em_count == 0u) {
		return total;
	}
	cam_open(CAM_SET_EMISSIVE, 3u);
	let u = rng_f32(rng);
	var lo = 0u;
	var hi = em_count - 1u;
	while (lo < hi) {
		let mid = (lo + hi) >> 1u;
		if (emissives[mid].y < u) {
			lo = mid + 1u;
		} else {
			hi = mid;
		}
	}
	let et = emissives[lo];
	let tri = tris[u32(et.x + 0.5)];
	let su0 = sqrt(rng_f32(rng));
	let b1 = rng_f32(rng) * su0;
	let b2 = su0 - b1;
	let delta = tri.v0_u0.xyz + tri.e1_v0.xyz * b1 + tri.e2_area.xyz * b2 - pos;
	let dist_sq = dot(delta, delta);
	if (dist_sq < 1e-6) {
		return total;
	}
	let dist = sqrt(dist_sq);
	let ldir = delta / dist;
	var cos_emit = -dot(tri.fn_v2.xyz, ldir);
	if ((tri.meta.x & 1u) != 0u) {
		cos_emit = abs(cos_emit);
	}
	if (cos_emit <= 0.0 || !cam_catches(s, ldir)) {
		return total;
	}
	let max_t = rq_emitter_reach(tri, dist, (*s).bias);
	if (max_t > 0.0) {
		let shadow = cam_start(s, pos, ldir, max_t);
		if (!shadow.ok || cam_occluded(shadow.orig, shadow.dir, shadow.start, shadow.limit, CAM_MASK_SHADOW)) {
			return total;
		}
	}
	let pdf_a = max(et.z, 1e-12);
	var w = 1.0;
	if (mis) {
		w = cam_power_heuristic(pdf_a * dist_sq / cos_emit, cam_pdf(s, ldir));
	}
	let em = cam_emission(tri, vec2<f32>(b1, b2)) * (cos_emit / max(dist_sq, 1e-4) / pdf_a * w);
	let lit = clamp_rad(cam_eval_cos(s, ldir, !mis, rng) * em, RQ_MAX_SAMPLE_CLAMP);
	if (CAM_GUIDES) {
		(*s).direct_diffuse = (*s).direct_diffuse + lit * cam_share((*s).shown_diffuse * em, lit);
	}
	return total + lit;
}

// cam_hit_emission is the light the front of a surface a path reaches sends back along it, weighted against light sampling.
fn cam_hit_emission(tri: RQTri, bary: vec2<f32>, dir: vec3<f32>, t: f32, bsdf_pdf: f32) -> vec3<f32> {
	if (dot(tri.fn_v2.xyz, dir) > 0.0 && (materials_aux[cam_material(tri.meta.y)].w & 1u) == 0u) {
		return vec3<f32>(0.0);
	}
	var e = cam_emission(tri, bary);
	let inv_flux = work[CAM_WORK_IMAGE].w;
	if (bsdf_pdf > 0.0 && inv_flux > 0.0 && (e.x > 0.0 || e.y > 0.0 || e.z > 0.0)) {
		let lum = luminance3(bitcast<vec4<f32>>(materials_aux[tri.meta.y * 6u + 1u]).xyz);
		let cos_e = abs(dot(tri.fn_v2.xyz, dir));
		if (lum > 1e-6 && tri.e2_area.w > 1e-8 && cos_e > 1e-6) {
			e = e * cam_power_heuristic(bsdf_pdf, lum * inv_flux * t * t / cos_e);
		}
	}
	return e;
}

// cam_strays is strayEmitters: the emissive surfaces a sampled direction meets before t_max that cast no shadow, at most 16 of them.
fn cam_strays(orig: vec3<f32>, dir: vec3<f32>, start: f32, t_max: f32, bsdf_pdf: f32) -> vec3<f32> {
	var sum = vec3<f32>(0.0);
	var from_t = start;
	for (var i = 0u; i < 16u && from_t < t_max; i = i + 1u) {
		let h = cam_trace(orig, dir, from_t, t_max, CAM_MASK_STRAY);
		if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
			break;
		}
		let tri = tris[h.instance_custom_data + h.primitive_index];
		sum = sum + cam_hit_emission(tri, h.barycentrics, dir, h.t, bsdf_pdf);
		from_t = h.t + max(rq_close_bias(rq_ray_bias(tri, h.t)), h.t * 1e-5);
	}
	return sum;
}

// cam_ray_mask is what a ray sees that leaves a surface of face normal fn_v toward l.
fn cam_ray_mask(diffuse: bool, l: vec3<f32>, fn_v: vec3<f32>) -> u32 {
	if (diffuse) {
		return CAM_MASK_DIFFUSE;
	}
	return select(CAM_MASK_GLOSSY, CAM_MASK_TRANSMISSION, dot(l, fn_v) < 0.0);
}

// ---- Paths ----

fn cam_lens(orig: ptr<function, vec3<f32>>, dir: ptr<function, vec3<f32>>, rng: ptr<function, u32>) {
	let eye = work[CAM_WORK_LENS];
	let fwd = work[CAM_WORK_LENS + 1u];
	let dx = work[CAM_WORK_LENS + 2u];
	let dy = work[CAM_WORK_LENS + 3u];
	let dist = (eye.w - dot(*orig - eye.xyz, fwd.xyz)) / dot(*dir, fwd.xyz);
	cam_open(CAM_SET_LENS, 2u);
	let radius = sqrt(rng_f32(rng));
	let t = rng_f32(rng);
	var rim = vec2<f32>(cos(2.0 * RQ_PI * t), sin(2.0 * RQ_PI * t));
	if (fwd.w > 0.0) {
		let side = floor(t * fwd.w);
		let e = work[CAM_WORK_LENS + 4u].x * (2.0 * (t * fwd.w - side) - 1.0);
		let a = dx.w + 2.0 * RQ_PI * side / fwd.w;
		rim = vec2<f32>(dy.w * cos(a) - e * sin(a), dy.w * sin(a) + e * cos(a));
	}
	let offset = (dx.xyz * rim.x + dy.xyz * rim.y) * radius;
	*orig = *orig + offset;
	*dir = normalize(*dir * dist - offset);
}

@compute @workgroup_size(8, 8)
fn render_camera_full(@builtin(global_invocation_id) gid: vec3<u32>) {
	let tile = bitcast<vec4<u32>>(work[CAM_WORK_TILE]);
	if (gid.x >= tile.z || gid.y >= tile.w) {
		return;
	}
	let px = tile.x + gid.x;
	let py = tile.y + gid.y;
	let fw = work[CAM_WORK_IMAGE].x;
	let fh = work[CAM_WORK_IMAGE].y;
	let pixel = py * u32(fw + 0.5) + px;
	let slice = bitcast<vec4<u32>>(work[CAM_WORK_SLICE]);
	let max_bounces = params.counts.z;
	let direct_only = (params.extra.y & 64u) != 0u;
	let sky_lights = (params.extra.y & 2u) != 0u || params.ambient.x != 0.0 || params.ambient.y != 0.0 || params.ambient.z != 0.0;

	let film = CAM_FILM_VEC4S * pixel;
	let guides = film + CAM_FILM_VEC4S - CAM_GUIDE_VEC4S;
	var sum = output[film].xyz;
	var m2 = vec3<f32>(0.0);
	var stable = false;
	var last = slice.x + slice.y;
	var s = slice.x;
	if (CAM_PLANNED) {
		last = min(last, bitcast<u32>(output[film].w));
	}
	if (CAM_ADAPTIVE) {
		// The top bit of the count marks a pixel that has settled.
		let counted = bitcast<u32>(output[film].w);
		if ((counted & 0x80000000u) != 0u) {
			return;
		}
		let second = output[film + 1u];
		m2 = second.xyz;
		stable = second.w > 0.5;
	}
	if (s >= last) {
		return;
	}
	var settled = false;

	// What PassDenoise adds up over the samples; see denoiseGuides in denoise_guides.go for its terms.
	var g_diffuse = vec4<f32>(0.0);  // diffuse light, its squared luminance
	var g_albedo = vec4<f32>(0.0);   // color of the diffuse lobes, samples that reached a guide surface
	var g_specular = vec4<f32>(0.0); // color of the rest, the squared luminance of its light
	var g_normal = vec4<f32>(0.0);   // normal, distance
	if (CAM_GUIDES) {
		g_diffuse = output[guides];
		g_albedo = output[guides + 1u];
		g_specular = output[guides + 2u];
		g_normal = output[guides + 3u];
	}
	var guided = false;                // the path has left its guide surface
	var guide_share = vec3<f32>(0.0);  // the diffuse lobes' share of what it brings back from there
	var through = vec3<f32>(1.0);      // what the smooth surfaces before it let through
	var travelled = 0.0;
	var lit_diffuse = vec3<f32>(0.0);

	// One loop runs all the samples, so an invocation whose path ends starts its next one while its neighbors still trace theirs.
	var alive = false;
	var started = false;
	var rng = 0u;
	var orig = vec3<f32>(0.0);
	var dir = vec3<f32>(0.0);
	var radiance = vec3<f32>(0.0);
	var throughput = vec3<f32>(1.0);
	var start = 0.0; // Ray.start
	var bsdf_pdf = 0.0;
	var diffused = false;
	var seen = CAM_MASK_CAMERA; // what the path's current ray sees
	var depth = 0u;
	var vertex = vec3<f32>(0.0); // the surface the ray comes from, as light sampling saw it
	loop {
		if (!alive) {
			if (started) {
				if (!cam_finite(radiance.x + radiance.y + radiance.z)) {
					radiance = vec3<f32>(0.0);
					lit_diffuse = vec3<f32>(0.0);
				}
				if (CAM_GUIDES) {
					let ld = luminance3(lit_diffuse);
					let lr = luminance3(max(radiance - lit_diffuse, vec3<f32>(0.0)));
					g_diffuse = g_diffuse + vec4<f32>(lit_diffuse, ld * ld);
					g_specular.w = g_specular.w + lr * lr;
				}
				let before = sum;
				sum = sum + radiance;
				s = s + 1u;
				if (CAM_ADAPTIVE) {
					let n = f32(s);
					let mean = sum / n;
					if (s > 1u) {
						m2 = m2 + (radiance - before / (n - 1.0)) * (radiance - mean);
					}
					if (s >= 16u && (s & 7u) == 0u) {
						let allowed = work[CAM_WORK_SLICE].w * max(abs(mean), vec3<f32>(1e-4));
						let calm = all(m2 <= allowed * allowed * (n * (n - 1.0)));
						if (calm && stable) {
							settled = true;
							break;
						}
						stable = calm;
					}
				}
			}
			if (s >= last) {
				break;
			}
			started = true;
			rng = rng_init(params.extra.z, pixel, s);
			cam_sobol_start(params.extra.z, pixel, s);
			cam_open(CAM_SET_PIXEL, 2u);
			let jx = rng_f32(&rng);
			let jy = rng_f32(&rng);
			let ndc = vec2<f32>(2.0 * (f32(px) + jx) / fw - 1.0, 1.0 - 2.0 * (f32(py) + jy) / fh);
			orig = cam_transform_point_inv_vp(vec3<f32>(ndc, 0.0));
			dir = safe_norm(cam_transform_point_inv_vp(vec3<f32>(ndc, 1.0)) - orig, vec3<f32>(0.0, 0.0, -1.0));
			if (CAM_LENS) {
				cam_lens(&orig, &dir, &rng);
			}
			radiance = vec3<f32>(0.0);
			throughput = vec3<f32>(1.0);
			bsdf_pdf = 0.0;
			diffused = false;
			seen = CAM_MASK_CAMERA;
			depth = 0u;
			start = 0.0;
			alive = true;
			cam_filter_start();
			if (CAM_GUIDES) {
				guided = false;
				through = vec3<f32>(1.0);
				travelled = 0.0;
				lit_diffuse = vec3<f32>(0.0);
			}
		}

		// The path ends here unless it scatters below.
		alive = false;
		cam_vertex(depth + 1u);
		let h = cam_trace(orig, dir, start, 1e20, seen);
		let hit = h.kind != RAY_QUERY_INTERSECTION_NONE;
		var emitters_found = false;
		if (depth > 0u) {
			var c = vec3<f32>(0.0);
			if (CAM_SHADOW_VIEW && bsdf_pdf > 0.0) {
				// emittersAlong: a sampled direction takes the emitters shadow rays would find unoccluded, since those are what light sampling is weighed against.
				let e = cam_trace(orig, dir, start, 1e20, CAM_MASK_SHADOW);
				let found = e.kind != RAY_QUERY_INTERSECTION_NONE;
				c = cam_lights_along(orig, dir, select(1e20, e.t, found), bsdf_pdf);
				if (found) {
					let et = tris[e.instance_custom_data + e.primitive_index];
					if (et.meta.y != RQ_NONE_U32 && (materials_aux[et.meta.y * 6u + 3u].w & 8u) == 0u) {
						c = c + cam_hit_emission(et, e.barycentrics, dir, e.t, bsdf_pdf);
					}
				}
				if (CAM_STRAYS) {
					c = c + cam_strays(orig, dir, start, select(1e20, e.t, found), bsdf_pdf);
				}
				emitters_found = true;
			} else {
				c = cam_lights_along(orig, dir, select(1e20, h.t, hit), bsdf_pdf);
			}
			c = cam_limit(throughput * c, depth > 1u, diffused);
			radiance = radiance + c;
			if (CAM_GUIDES && guided) {
				lit_diffuse = lit_diffuse + c * guide_share;
			}
		}
		if (!hit) {
			if (CAM_GUIDES && !guided) {
				g_specular = g_specular + vec4<f32>(through, 0.0);
			}
			if (depth == 0u) {
				radiance = cam_limit(cam_eval_sky_bg(dir), false, false);
			} else {
				var c = throughput * eval_sky(dir);
				if (CAM_ENVIRONMENT) {
					// Light sampling at the first surface is not clamped, so its other half must not be either.
					c = cam_limit(c * cam_environment_weight(vertex, dir, bsdf_pdf), depth > 1u, diffused && depth > 1u);
				} else {
					c = cam_limit(c, depth > 1u, diffused);
				}
				radiance = radiance + c;
				if (CAM_GUIDES && guided) {
					lit_diffuse = lit_diffuse + c * guide_share;
				}
			}
			continue;
		}
		let tri = tris[h.instance_custom_data + h.primitive_index];
		if (tri.meta.y == RQ_NONE_U32) {
			continue;
		}
		let em = cam_material(tri.meta.y);
		let pos = orig + dir * h.t;
		let norms = hit_normals(tri, h.barycentrics, dir);
		let back_face = dot(tri.fn_v2.xyz, dir) > 0.0;
		var vx: CamVertex;
		vx.v = -dir;
		vx.n = norms[0];
		vx.fn_v = norms[1];
		vx.bias = rq_ray_bias(tri, h.t);
		if (dot(vx.n, vx.v) <= 0.0) {
			vx.n = vx.fn_v;
		}
		vx.edge = rq_edge(tri, pos, h.barycentrics, vx.n, vx.fn_v);
		if (!emitters_found && (materials_aux[tri.meta.y * 6u + 3u].w & 8u) == 0u) {
			let c = cam_limit(throughput * cam_hit_emission(tri, h.barycentrics, dir, h.t, bsdf_pdf), depth > 1u, diffused);
			radiance = radiance + c;
			if (CAM_GUIDES) {
				if (guided) {
					lit_diffuse = lit_diffuse + c * guide_share;
				} else if (c.x > 0.0 || c.y > 0.0 || c.z > 0.0) {
					g_specular = g_specular + vec4<f32>(through * min(cam_emission(tri, h.barycentrics), vec3<f32>(1.0)), 0.0);
				}
			}
		}
		if (CAM_GUIDES) {
			travelled = travelled + h.t;
		}
		if (CAM_GLASS && back_face && (materials_aux[em].w & 17u) == 16u) {
			// Inside a transmissive solid.
			let absorb = bitcast<vec4<f32>>(materials_aux[em + 7u]);
			if (absorb.w > 0.0) {
				let absorbed = pow(absorb.xyz, vec3<f32>(h.t * absorb.w));
				throughput = throughput * absorbed;
				if (CAM_GUIDES) {
					through = through * absorbed;
				}
			}
			if (depth >= max_bounces) {
				continue;
			}
			var uv = cam_uv(tri, h.barycentrics);
			var alpha = cam_ggx_alpha(bitcast<vec4<f32>>(materials_aux[tri.meta.y * 6u + 5u]).x);
			if (CAM_FILTER_GLOSSY) {
				alpha = max(alpha, cam_alpha_floor);
			}
			let r = cam_leave_solid(em, &uv, vx.n, vx.fn_v, vx.v, alpha, &rng);
			if (!r.ok) {
				continue;
			}
			if (CAM_FILTER_GLOSSY) {
				cam_filter(cam_leave_solid_pdf(vx.n, vx.v, r.dir, alpha, cam_effective_ior(bitcast<f32>(materials_aux[em].y))));
			}
			throughput = throughput * r.weight;
			orig = cam_leave(&vx, pos, r.dir);
			start = rq_close_bias(vx.bias);
			dir = r.dir;
			if (CAM_RAY_FLAGS) {
				seen = cam_ray_mask(false, dir, vx.fn_v);
			}
			bsdf_pdf = 0.0;
			depth = depth + 1u;
			alive = true;
			continue;
		}
		cam_shade(&vx, tri, h.barycentrics, dir);
		if (vx.unlit) {
			if (!diffused) {
				radiance = radiance + cam_limit(throughput * (vx.base + cam_emission(tri, h.barycentrics)), depth > 1u, false);
			}
			if (CAM_GUIDES && !guided) {
				g_albedo.w = g_albedo.w + 1.0;
				g_specular = g_specular + vec4<f32>(through * min(vx.base + cam_emission(tri, h.barycentrics), vec3<f32>(1.0)), 0.0);
				g_normal = g_normal + vec4<f32>(vx.n, travelled);
			}
			continue;
		}
		let at_end = depth >= max_bounces;
		let direct = cam_direct_light(pos, &vx, !at_end, &rng);
		let c = cam_limit(throughput * direct, depth > 0u, diffused);
		radiance = radiance + c;
		if (CAM_ENVIRONMENT && (!at_end || (direct_only && sky_lights))) {
			let sky = cam_environment_light(pos, &vx, at_end, &rng);
			let c_sky = cam_limit(throughput * sky, depth > 0u, diffused);
			radiance = radiance + c_sky;
			vertex = pos;
			if (CAM_GUIDES) {
				lit_diffuse = lit_diffuse + c_sky * select(vx.sky_share, guide_share, guided);
			}
		}
		var smooth_here = false;
		if (CAM_GUIDES) {
			if (guided) {
				lit_diffuse = lit_diffuse + c * guide_share;
			} else {
				lit_diffuse = lit_diffuse + c * cam_share(vx.direct_diffuse, direct);
				let k = (1.0 - vx.metallic) * (1.0 - vx.trans);
				smooth_here = !at_end && k < CAM_SMOOTH_DIFFUSE && vx.alpha <= CAM_SMOOTH_ALPHA;
				if (!smooth_here) {
					var n = vx.n;
					if (CAM_NORMAL_MAPS && vx.micro) {
						n = vx.wp;
					}
					let nv = clamp(dot(n, vx.v), 1e-4, 1.0);
					let coat = vx.coat * cam_schlick(0.04, nv);
					let rest = (vx.f0 + (vec3<f32>(1.0) - vx.f0) * pow(1.0 - nv, 5.0)) * (1.0 - coat) + vec3<f32>(coat) + vx.base * ((1.0 - vx.metallic) * vx.trans);
					g_albedo = g_albedo + vec4<f32>(through * (vx.base * (k * (1.0 - vx.ss_amount)) + vx.ss + vx.sheen.xyz), 1.0);
					g_specular = g_specular + vec4<f32>(through * rest, 0.0);
					g_normal = g_normal + vec4<f32>(n, travelled);
				}
			}
		}
		if (at_end && !(direct_only && sky_lights)) {
			continue;
		}
		let next = cam_scatter(&vx, &rng);
		if (!next.ok) {
			continue;
		}
		throughput = throughput * next.weight;
		let ray = cam_start(&vx, pos, next.dir, 1e20);
		if (!ray.ok) {
			continue;
		}
		orig = ray.orig;
		start = ray.start;
		// A reflection below the face of a rounded surface is still a reflection.
		var facing = vx.fn_v;
		if (vx.edge.curved && cam_over(&vx, next.dir)) {
			facing = vx.edge.ng;
		}
		if (CAM_GUIDES && !guided) {
			if (smooth_here) {
				through = through * select(mix(vec3<f32>(1.0), vx.base, vx.metallic), vx.base, dot(next.dir, facing) < 0.0);
			} else {
				guided = true;
				guide_share = next.share;
			}
		}
		if (at_end) {
			// DirectOnly still gathers the sky along one direction, if it escapes.
			if (!cam_occluded(orig, next.dir, start, 1e20, select(CAM_MASK_SHADOW, cam_ray_mask(next.diffuse, next.dir, facing), CAM_RAY_FLAGS))) {
				var c = throughput * eval_sky(next.dir);
				if (CAM_ENVIRONMENT) {
					c = cam_limit(c * cam_environment_weight(pos, next.dir, next.pdf), depth > 0u, diffused);
				} else {
					c = cam_limit(c, depth > 0u, diffused || next.diffuse);
				}
				radiance = radiance + c;
				if (CAM_GUIDES) {
					lit_diffuse = lit_diffuse + c * guide_share;
				}
			}
			continue;
		}
		diffused = diffused || next.diffuse;
		if (throughput.x < 1e-4 && throughput.y < 1e-4 && throughput.z < 1e-4) {
			continue;
		}
		dir = next.dir;
		if (CAM_RAY_FLAGS) {
			seen = cam_ray_mask(next.diffuse, dir, facing);
		}
		if (CAM_FILTER_GLOSSY) {
			cam_filter(cam_scatter_pdf(&vx, dir, facing, next.pdf));
		}
		bsdf_pdf = next.pdf;
		depth = depth + 1u;
		alive = true;
	}

	if (CAM_ADAPTIVE) {
		output[film] = vec4<f32>(sum, bitcast<f32>(s | select(0u, 0x80000000u, settled)));
		output[film + 1u] = vec4<f32>(m2, select(0.0, 1.0, stable));
	} else {
		output[film] = vec4<f32>(sum, output[film].w);
	}
	if (CAM_GUIDES) {
		output[guides] = g_diffuse;
		output[guides + 1u] = g_albedo;
		output[guides + 2u] = g_specular;
		output[guides + 3u] = g_normal;
	}
}
`
