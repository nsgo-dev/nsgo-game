package lightbake

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// rqCameraFeatures are the parts of the camera shader a scene needs. Each becomes a constant of the shader, so a scene pays neither the compile time nor the registers of what it does not use.
type rqCameraFeatures struct {
	layered      bool // some material has more than a metallic-roughness base: a coat, transmission, sheen, subsurface, anisotropy, specular inputs, a film or an IOR of its own
	normalMaps   bool
	triplanar    bool
	glass        bool
	alphaTest    bool // some triangle lets rays through where its material says so
	shadowView   bool // shadow rays see other triangles than the paths do
	rayFlags     bool // some object is hidden from some kinds of rays
	strays       bool // some emissive surface casts no shadow, so light sampling sees it through what shadow rays pass
	lens         bool
	adaptive     bool
	planned      bool // every pixel has a sample count of its own
	linked       bool // some light leaves out some surface (see lightLinks)
	shadowLinks  bool // or some surface does not block some light
	specularCuts bool // some light has a SpecularCut
	guides       bool // the film also holds what PassDenoise records
	sobol        bool // the paths draw from the Sobol sequence
	sky          bool // light sampling also looks for the sky
	portals      bool // through portals
	splitSky     bool // and sees it past other objects from diffuse lobes than from glossy ones
	clamps       bool // ClampDirect or ClampIndirect
	filter       bool // FilterGlossy
	manyRays     bool // the lights, the emissive surfaces and the sky can bring a vertex more rays than rqCamRays
	moreRays     bool // and more than rqCamManyRays
	pickLight    bool // the scene has lamps enough to pick one from (see lampPick)
}

// anyMaterial is f with the parts that the materials and the number of emissive surfaces of a scene decide on. Triplanar maps and more than rqCamManyRays rays keep shaders of their own: few scenes have them.
func (f rqCameraFeatures) anyMaterial() rqCameraFeatures {
	f.layered, f.normalMaps, f.glass, f.alphaTest, f.manyRays = true, true, true, true, true
	return f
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

// rays returns how many rays wait at a path vertex.
func (f rqCameraFeatures) rays() int {
	if f.manyRays {
		return rqCamManyRays
	}
	return rqCamRays
}

// rayVec2s returns how many vec2<u32>s such a ray takes.
func (f rqCameraFeatures) rayVec2s() int {
	if f.shadowLinks {
		return 4
	}
	return 3
}

// rqCamMapBits returns the bits that stand for the maps of these names of rqCamMapNames in a material's record.
func rqCamMapBits(names ...string) uint32 {
	var bits uint32
	for _, n := range names {
		bits |= 1 << slices.Index(rqCamMapNames[:], n)
	}
	return bits
}

// cameraFullWGSL returns the camera shader with f's parts.
func (f rqCameraFeatures) wgsl() string {
	var b strings.Builder
	b.WriteString(rqCommonWGSL)
	b.WriteString(rqCameraRandomWGSL)
	if f.sobol {
		b.WriteString(rqSobolRandomWGSL)
	} else {
		b.WriteString(rqIndependentRandomWGSL)
	}
	for _, c := range [...]struct {
		name string
		on   bool
	}{
		{"LAYERED", f.layered}, {"NORMAL_MAPS", f.normalMaps}, {"TRIPLANAR", f.triplanar}, {"GLASS", f.glass}, {"ALPHA", f.alphaTest},
		{"SHADOW_VIEW", f.shadowView}, {"RAY_FLAGS", f.rayFlags}, {"STRAYS", f.strays}, {"LENS", f.lens}, {"ADAPTIVE", f.adaptive}, {"PLANNED", f.planned}, {"SPECULAR_CUTS", f.specularCuts}, {"LIGHT_LINKS", f.linked}, {"SHADOW_LINKS", f.shadowLinks}, {"GUIDES", f.guides},
		{"ENVIRONMENT", f.sky}, {"PORTALS", f.portals}, {"SPLIT_SKY", f.splitSky}, {"CLAMPS", f.clamps}, {"FILTER_GLOSSY", f.filter}, {"MORE_RAYS", f.moreRays}, {"PICK_LIGHT", f.pickLight}, {"SUMS_IN_FILM", f.layered && f.normalMaps},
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
	}{{"PIXEL", setPixel}, {"LENS", setLens}, {"BSDF", setBSDF}, {"FRESNEL", setFresnel}, {"GLOSSY", setGlossy}, {"EMISSIVE", setEmissive}, {"LIGHT", setLight}, {"ENVIRONMENT", setEnvironment}, {"COVERAGE", setCoverage}, {"LIGHT_TREE", setLightTree}} {
		fmt.Fprintf(&b, "const CAM_SET_%s: u32 = %du;\n", set.name, uint32(set.set))
	}
	fmt.Fprintf(&b, "const CAM_RAYS: u32 = %du;\nconst CAM_RAY_VEC2S: u32 = %du;\nconst CAM_WORKGROUP_RAYS: u32 = %du;\n", f.rays(), f.rayVec2s(), f.rayVec2s()*64*f.rays())
	fmt.Fprintf(&b, "const CAM_SET_NONE: u32 = 0xffffffffu;\n")
	fmt.Fprintf(&b, "const CAM_SOBOL_VERTICES: u32 = %du;\n", sobolVertices)
	fmt.Fprintf(&b, "const CAM_MATERIAL_VEC4S: u32 = %du;\n", rqCamMaterialVec4s)
	fmt.Fprintf(&b, "const CAM_FILM_VEC4S: u32 = %du;\n", f.filmStride()/16)
	fmt.Fprintf(&b, "const CAM_GUIDE_VEC4S: u32 = %du;\n", rqCamGuideVec4s)
	fmt.Fprintf(&b, "const CAM_SHARP: f32 = %g;\nconst CAM_PICKED_FLOOR: f32 = %g;\n", float32(sharpPdf), float32(pickedFloor))
	fmt.Fprintf(&b, "const CAM_SMOOTH_ALPHA: f32 = %g;\nconst CAM_SMOOTH_DIFFUSE: f32 = %g;\n", guideSmoothAlpha, guideSmoothDiffuse)
	for i, name := range rqCamMapNames {
		fmt.Fprintf(&b, "const CAM_MAP_%s: u32 = %du;\n", name, rqCamMaterialScalars+2*i)
	}
	surface := rqCamMapBits("BASE", "MR", "OCCLUSION")
	if f.normalMaps {
		surface |= rqCamMapBits("NORMAL")
	}
	layers := rqCamMapBits("TRANSMISSION", "SHEEN_COLOR", "SHEEN_ROUGHNESS", "SPECULAR", "SPECULAR_COLOR", "FILM", "FILM_THICKNESS", "SUBSURFACE", "SUBSURFACE_COLOR", "THICKNESS")
	if f.layered {
		surface |= layers
	}
	for _, set := range [...]struct {
		name string
		bits uint32
	}{
		{"SRGB_MAPS", rqCamMapBits("BASE", "EMISSIVE", "SHEEN_COLOR", "SPECULAR_COLOR", "SUBSURFACE_COLOR")},
		{"READ_SURFACE", surface}, {"READ_LAYERS", layers},
		{"READ_BASE", rqCamMapBits("BASE")}, {"READ_EMISSIVE", rqCamMapBits("EMISSIVE")}, {"READ_MR", rqCamMapBits("MR")}, {"READ_OCCLUSION", rqCamMapBits("OCCLUSION")}, {"READ_NORMAL", rqCamMapBits("NORMAL")},
		{"READ_INSIDE", rqCamMapBits("SPECULAR", "SPECULAR_COLOR", "FILM", "FILM_THICKNESS")},
	} {
		fmt.Fprintf(&b, "const CAM_%s: u32 = %du;\n", set.name, set.bits)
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

const CAM_LOBE_SPECULAR: u32 = 0u;
const CAM_LOBE_COAT: u32 = 1u;
const CAM_LOBE_TRANSMISSION: u32 = 2u;

// What cam_eval_cos is asked for.
const CAM_EVAL_DIFFUSE: u32 = 0u;
const CAM_EVAL_SAMPLED: u32 = 1u;
const CAM_EVAL_WHOLE: u32 = 2u;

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

// cam_wrap is wrap_texel_idx for the two texels i along a side of n.
fn cam_wrap(i: vec2<f32>, n: u32, mode: u32) -> vec2<u32> {
	let side = f32(n);
	let period = select(side, 2.0 * side, mode == 2u);
	var m = i;
	if (mode != 1u) {
		m = i - floor(i / period) * period;
		m = select(m, m + period, m < vec2<f32>(0.0));
		m = select(m, vec2<f32>(period - 1.0) - m, vec2<bool>(mode == 2u && m.x >= side, mode == 2u && m.y >= side));
	}
	return vec2<u32>(clamp(m, vec2<f32>(0.0), vec2<f32>(side - 1.0)));
}

fn cam_texel(at: u32, srgb: bool) -> vec4<f32> {
	let word = textures[at];
	let c = vec4<f32>(f32(word & 255u), f32((word >> 8u) & 255u), f32((word >> 16u) & 255u), f32(word >> 24u)) * (1.0 / 255.0);
	if (srgb) {
		let curve = pow((c.xyz + vec3<f32>(0.055)) * (1.0 / 1.055), vec3<f32>(2.4));
		return vec4<f32>(select(curve, c.xyz * (1.0 / 12.92), c.xyz <= vec3<f32>(0.04045)), c.w);
	}
	return c;
}

// cam_tex is sample_tex_srgb and sample_tex_linear in one.
fn cam_tex(tex_idx: u32, uv: vec2<f32>, sampler_bits: u32, srgb: bool) -> vec4<f32> {
	if (tex_idx >= textures[0]) {
		return vec4<f32>(1.0);
	}
	let hb = 4u + tex_idx * 4u;
	let first = textures[hb];
	let w = textures[hb + 1u];
	let h = textures[hb + 2u];
	if (w == 0u || h == 0u) {
		return vec4<f32>(1.0);
	}
	let nearest = (sampler_bits & 16u) != 0u;
	var at = uv * vec2<f32>(f32(w), f32(h)) - vec2<f32>(select(0.5, 0.0, nearest));
	if (!(abs(at.x) < 1e30) || !(abs(at.y) < 1e30)) {
		at = vec2<f32>(0.0);
	}
	let low = floor(at);
	let t = select(at - low, vec2<f32>(0.0), vec2<bool>(nearest));
	let x = cam_wrap(vec2<f32>(low.x, low.x + 1.0), w, sampler_bits & 3u);
	let y = cam_wrap(vec2<f32>(low.y, low.y + 1.0), h, (sampler_bits >> 2u) & 3u) * w + vec2<u32>(first);
	return mix(mix(cam_texel(y.x + x.x, srgb), cam_texel(y.x + x.y, srgb), t.x), mix(cam_texel(y.y + x.x, srgb), cam_texel(y.y + x.y, srgb), t.x), t.y);
}

fn cam_map_present(rec: u32) -> bool {
	return materials_aux[rec].x != RQ_NONE_U32;
}

// cam_map_at reads the map recorded at rec at uv, before its transform.
fn cam_map_at(rec: u32, uv: vec2<f32>, srgb: bool) -> vec4<f32> {
	let a = materials_aux[rec];
	let b = bitcast<vec4<f32>>(materials_aux[rec + 1u]);
	let at = vec2<f32>(bitcast<f32>(a.z) * uv.x + bitcast<f32>(a.w) * uv.y + b.x, b.y * uv.x + b.z * uv.y + b.w);
	return cam_tex(a.x, at, a.y & 255u, srgb);
}

fn cam_map(rec: u32, c: ptr<function, CamUV>, srgb: bool) -> vec4<f32> {
	var at = select((*c).uv0, (*c).uv1, (materials_aux[rec].y & 256u) != 0u);
	if (!(CAM_TRIPLANAR && (*c).triplanar)) {
		return cam_map_at(rec, at, srgb);
	}
	var sum = vec4<f32>(0.0);
	var planes = array<vec2<f32>, 3>((*c).x, (*c).y, (*c).z);
	for (var i = 0u; i < 3u; i = i + 1u) {
		sum = sum + cam_map_at(rec, planes[i], srgb) * (*c).weights[i];
	}
	return sum;
}

fn cam_material(mi: u32) -> u32 {
	return bitcast<u32>(work[CAM_WORK_SLICE].z) + mi * CAM_MATERIAL_VEC4S;
}

// CamMaps are the maps of a material at a hit, 1 where it has none.
struct CamMaps {
	base: vec3<f32>,
	emissive: vec3<f32>,
	metallic: f32,
	roughness: f32,
	occlusion: f32,
	normal: vec3<f32>,
	transmission: f32,
	sheen: vec4<f32>,      // color, roughness
	specular: vec4<f32>,   // color, strength
	film: f32,
	film_thickness: f32,
	subsurface: vec4<f32>, // color, amount
	thickness: f32,
}

// cam_read_maps reads the maps of material em named by the bits of wanted. Every place that reads one is compiled into the shader on its own, so the ones only layered materials have share a loop, and all of them where each is read along three axes.
fn cam_read_maps(em: u32, uv: ptr<function, CamUV>, wanted: u32) -> CamMaps {
	var m: CamMaps;
	m.base = vec3<f32>(1.0);
	m.emissive = vec3<f32>(1.0);
	m.metallic = 1.0;
	m.roughness = 1.0;
	m.occlusion = 1.0;
	m.transmission = 1.0;
	m.sheen = vec4<f32>(1.0);
	m.specular = vec4<f32>(1.0);
	m.film = 1.0;
	m.film_thickness = 1.0;
	m.subsurface = vec4<f32>(1.0);
	m.thickness = 1.0;
	var left = materials_aux[em + 6u].z & wanted;
	if (!CAM_TRIPLANAR) {
		if ((left & CAM_READ_BASE) != 0u) {
			m.base = cam_map(em + CAM_MAP_BASE, uv, true).xyz;
		}
		if ((left & CAM_READ_EMISSIVE) != 0u) {
			m.emissive = cam_map(em + CAM_MAP_EMISSIVE, uv, true).xyz;
		}
		if ((left & CAM_READ_MR) != 0u) {
			let c = cam_map(em + CAM_MAP_MR, uv, false);
			m.roughness = c.y;
			m.metallic = c.z;
		}
		if ((left & CAM_READ_OCCLUSION) != 0u) {
			m.occlusion = cam_map(em + CAM_MAP_OCCLUSION, uv, false).x;
		}
		if (CAM_NORMAL_MAPS && (left & CAM_READ_NORMAL) != 0u) {
			m.normal = cam_map(em + CAM_MAP_NORMAL, uv, false).xyz;
		}
		left = left & CAM_READ_LAYERS;
	}
	if (!CAM_LAYERED && !CAM_GLASS && !CAM_TRIPLANAR) {
		return m;
	}
	while (left != 0u) {
		let i = firstTrailingBit(left);
		left = left & (left - 1u);
		let c = cam_map(em + CAM_MAP_BASE + 2u * i, uv, ((CAM_SRGB_MAPS >> i) & 1u) != 0u);
		switch (CAM_MAP_BASE + 2u * i) {
			case CAM_MAP_BASE: { m.base = c.xyz; }
			case CAM_MAP_EMISSIVE: { m.emissive = c.xyz; }
			case CAM_MAP_MR: { m.roughness = c.y; m.metallic = c.z; }
			case CAM_MAP_OCCLUSION: { m.occlusion = c.x; }
			case CAM_MAP_NORMAL: { m.normal = c.xyz; }
			case CAM_MAP_TRANSMISSION: { m.transmission = c.x; }
			case CAM_MAP_SHEEN_COLOR: { m.sheen = vec4<f32>(c.xyz, m.sheen.w); }
			case CAM_MAP_SHEEN_ROUGHNESS: { m.sheen.w = c.w; }
			case CAM_MAP_SPECULAR: { m.specular.w = c.w; }
			case CAM_MAP_SPECULAR_COLOR: { m.specular = vec4<f32>(c.xyz, m.specular.w); }
			case CAM_MAP_FILM: { m.film = c.x; }
			case CAM_MAP_FILM_THICKNESS: { m.film_thickness = c.y; }
			case CAM_MAP_SUBSURFACE: { m.subsurface.w = c.w; }
			case CAM_MAP_SUBSURFACE_COLOR: { m.subsurface = vec4<f32>(c.xyz, m.subsurface.w); }
			case CAM_MAP_THICKNESS: { m.thickness = c.y; }
			default: {}
		}
	}
	return m;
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
	return cam_coverage(tri, ti, o, d) < opacity;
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

// cam_occluded reports whether a surface that mask sees hides the ray's end. With blockers, those of a light, only surfaces of these classes do.
fn cam_occluded(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32, mask: u32, blockers: u32) -> bool {
	var q: ray_query;
	var flags = RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_CULL_BACK_FACING;
	if (CAM_SHADOW_LINKS && blockers != 0u) {
		// Every surface is asked for its class, the opaque ones too.
		flags = flags | RAY_FLAG_FORCE_NO_OPAQUE;
	}
	rayQueryInitialize(&q, rq_scene, RayDesc(flags, mask, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		if (CAM_ALPHA || CAM_SHADOW_LINKS) {
			let c = rayQueryGetCandidateIntersection(&q);
			if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
				let ti = c.instance_custom_data + c.primitive_index;
				let blocks = !CAM_SHADOW_LINKS || blockers == 0u || (materials_aux[tris[ti].meta.y * 6u + 5u].w & blockers) != 0u;
				if (blocks && (!CAM_ALPHA || cam_stops(ti, c.barycentrics, origin, dir))) {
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

// CamVertex is a path vertex: its frame, its material as surface holds it, and its microsurface when it is normal-mapped. All of it is kept while the lobes are evaluated, which takes most of the registers there are, so what follows from the rest with little work is computed where it is used: the lobes' probabilities, their color at normal incidence and the microsurface's tangent facet.
struct CamVertex {
	n: vec3<f32>,
	fn_v: vec3<f32>,
	bias: f32, // see rq_ray_bias
	ng: vec3<f32>,  // the interpolated normal; see RQEdge
	curved: bool,
	raised: bool,   // its edge has a lift that matters
	v: vec3<f32>,
	base: vec3<f32>,
	metallic: f32,
	alpha: f32,
	occlusion: f32,

	// with CAM_LAYERED
	material: u32,         // see cam_material
	dielectric: vec3<f32>, // what its dielectric part reflects at normal incidence
	f90: f32,
	film: vec2<f32>,       // factor, thickness
	trans: f32,
	tangent: vec3<f32>,
	ss_wrap: f32,

	// with CAM_NORMAL_MAPS
	micro: bool,

	// A microsurface has neither sheen nor subsurface light, so they share these: see cam_sheen and cam_ss.
	facet: vec4<f32>, // sheen color and roughness, or wp and the share of its facet in what is seen from v, the rest of which is seen by way of the tangent facet
	level: vec4<f32>, // subsurface color and amount, or nd and the probability of its diffuse lobe

	shown_diffuse: vec3<f32>, // the diffuse, sheen and subsurface part of what cam_eval_cos returned last
	diffuse_pdf: f32,         // the same part of what cam_pdf did, without a microsurface and with CAM_SPLIT_SKY
}

fn cam_sheen(s: ptr<function, CamVertex>) -> vec4<f32> {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return vec4<f32>(0.0);
	}
	return (*s).facet;
}

fn cam_ss(s: ptr<function, CamVertex>) -> vec4<f32> {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return vec4<f32>(0.0);
	}
	return (*s).level;
}

// cam_coat is the clearcoat's strength and roughness, and the anisotropy and its rotation.
fn cam_coat(s: ptr<function, CamVertex>) -> vec4<f32> {
	return bitcast<vec4<f32>>(materials_aux[(*s).material + 1u]);
}

fn cam_coat_alpha(roughness: f32) -> f32 {
	if (CAM_FILTER_GLOSSY) {
		return cam_ggx_alpha(max(roughness, sqrt(cam_alpha_floor)));
	}
	return cam_ggx_alpha(roughness);
}

// cam_film_at is the film of s at cosine c.
fn cam_film_at(s: ptr<function, CamVertex>, c: f32) -> SpecularFilm {
	return specular_film_at(c, bitcast<f32>(materials_aux[(*s).material + 4u].y), (*s).film.y);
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

// cam_f0 is what the specular lobe of s reflects at normal incidence.
fn cam_f0(s: ptr<function, CamVertex>) -> vec3<f32> {
	if (CAM_LAYERED) {
		return mix((*s).dielectric, (*s).base, (*s).metallic);
	}
	return mix(vec3<f32>(0.04), (*s).base, (*s).metallic);
}

// cam_taken0 is what it takes from the base there.
fn cam_taken0(s: ptr<function, CamVertex>) -> vec3<f32> {
	return mix(vec3<f32>(cam_max3((*s).dielectric)), (*s).base, (*s).metallic);
}

// cam_fresnel is surface.fresnel: what the specular lobe reflects at cosine c to the microfacet, and what it takes from the base.
fn cam_fresnel(s: ptr<function, CamVertex>, c: f32) -> CamFresnel {
	var f: CamFresnel;
	let t = clamp(1.0 - c, 0.0, 1.0);
	let t2 = t * t;
	let t5 = t2 * t2 * t;
	let f0 = cam_f0(s);
	var f90 = 1.0;
	if (CAM_LAYERED) {
		f90 = (*s).f90;
	}
	f.reflected = f0 + (vec3<f32>(f90) - f0) * t5;
	f.taken = f.reflected;
	if (CAM_LAYERED) {
		let taken0 = cam_taken0(s);
		f.taken = taken0 + (vec3<f32>(f90) - taken0) * t5;
		if ((*s).film.x > 0.0) {
			let w = cam_film_at(s, c);
			let d = specular_film_reflectance(w, (*s).dielectric);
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
			let taken0 = cam_taken0(s);
			let bare = luminance3(taken0 + (vec3<f32>((*s).f90) - taken0) * pow(1.0 - nv, 5.0));
			w_spec = max(w_spec, 0.01 * (*s).film.x);
			weighed = min(min(bare, weighed), 0.95);
		}
		w_coat = cam_coat(s).x * cam_schlick(0.04, nv);
		p.coat_atten = 1.0 - w_coat;
		w_spec = w_spec * p.coat_atten;
		w_trans = w_diff * (*s).trans * (1.0 - weighed) * p.coat_atten;
		w_diff = w_diff * (1.0 - (*s).trans) * (1.0 - weighed) * p.coat_atten;
		let ss = cam_ss(s);
		if (ss.w > 0.0) {
			w_diff = w_diff * (1.0 - ss.w);
			w_sub = max(luminance3(ss.xyz), 0.0);
		}
		w_diff = w_diff + cam_max3(cam_sheen(s).xyz) * p.coat_atten;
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

// cam_mapped_normal returns the normal-mapped shading normal of a hit whose interpolated normal toward the ray's side is n and whose normal map reads texel, as perturbNormal and triplanarNormal do.
fn cam_mapped_normal(tri: RQTri, bary: vec2<f32>, uv: ptr<function, CamUV>, n: vec3<f32>, flipped: bool, em: u32, texel: vec3<f32>) -> vec3<f32> {
	let scale = bitcast<f32>(materials_aux[em + 6u].y);
	if (CAM_TRIPLANAR && (*uv).triplanar) {
		let bits = materials_aux[em].w;
		let us = select(1.0, -1.0, (bits & 2u) != 0u) * scale;
		let vs = select(1.0, -1.0, (bits & 4u) != 0u) * scale;
		let ln = (*uv).local_n;
		var planes = array<vec2<f32>, 3>((*uv).x, (*uv).y, (*uv).z);
		var o = vec3<f32>(0.0);
		for (var i = 0u; i < 3u; i = i + 1u) {
			let s = cam_map_at(em + CAM_MAP_NORMAL, planes[i], false).xyz * 2.0 - vec3<f32>(1.0);
			var along = vec3<f32>(ln.x + s.x * us, ln.y + s.y * vs, s.z * ln.z);
			if (i == 0u) {
				along = vec3<f32>(s.z * ln.x, ln.y + s.y * vs, ln.z + s.x * us);
			} else if (i == 1u) {
				along = vec3<f32>(ln.x + s.x * us, s.z * ln.y, ln.z - s.y * vs);
			}
			o = o + along * (*uv).weights[i];
		}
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
	let s = texel * 2.0 - vec3<f32>(1.0);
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

// cam_shade fills s, whose frame is set, with the material at a hit, whose maps read maps, or with unlit its color alone: rayTracer.shade, newSurface and newMicrosurface.
fn cam_shade(s: ptr<function, CamVertex>, tri: RQTri, bary: vec2<f32>, uv: ptr<function, CamUV>, maps: CamMaps, unlit: bool, dir: vec3<f32>) {
	let mb = tri.meta.y * 6u;
	let em = cam_material(tri.meta.y);
	let base_met = bitcast<vec4<f32>>(materials_aux[mb + 4u]);
	let rough_occ = bitcast<vec4<f32>>(materials_aux[mb + 5u]);

	var base = base_met.xyz * maps.base;
	if (tri.meta.z != RQ_NONE_U32) {
		base = base * max(eval_tri_vcolor(tri, bary).xyz, vec3<f32>(0.0));
	}
	(*s).base = max(base, vec3<f32>(0.0));
	if (unlit) {
		return;
	}
	let metallic = clamp(base_met.w * maps.metallic, 0.0, 1.0);
	var roughness = clamp(rough_occ.x * maps.roughness, 0.0, 1.0);
	if (CAM_FILTER_GLOSSY) {
		roughness = max(roughness, sqrt(cam_alpha_floor));
	}
	(*s).metallic = metallic;
	(*s).alpha = cam_ggx_alpha(roughness);
	(*s).occlusion = 1.0 + rough_occ.y * (maps.occlusion - 1.0);
	let n = (*s).n;
	if (CAM_LAYERED) {
		let trans_ior = bitcast<vec4<f32>>(materials_aux[em]);
		(*s).trans = clamp(trans_ior.x * maps.transmission, 0.0, 1.0);
		(*s).material = em;
		let coat = cam_coat(s);
		if (coat.z != 0.0) {
			(*s).tangent = material_rotate_tangent(n, cam_corner_tangent(tri, bary).xyz, coat.w);
		}
		(*s).facet = bitcast<vec4<f32>>(materials_aux[em + 2u]) * maps.sheen;
		let spec = bitcast<vec4<f32>>(materials_aux[em + 3u]) * maps.specular;
		let d = min(vec3<f32>(trans_ior.z) * spec.xyz, vec3<f32>(1.0)) * spec.w;
		(*s).f90 = mix(spec.w, 1.0, metallic);
		(*s).dielectric = d;
		let film = cam_film(em, maps);
		(*s).film = film.xz;
		var ss = bitcast<vec4<f32>>(materials_aux[em + 5u]);
		if (ss.w > 0.0) {
			let radius = bitcast<f32>(materials_aux[em + 6u].x) * maps.thickness;
			ss = ss * maps.subsurface;
			ss.w = clamp(ss.w, 0.0, 1.0);
			var curvature = 0.0;
			if (radius > 0.0) {
				curvature = cam_curvature(tri);
			}
			(*s).level = vec4<f32>((*s).base * ss.xyz * (ss.w * (1.0 - metallic) * (1.0 - (*s).trans)), ss.w);
			(*s).ss_wrap = material_subsurface_wrap_curved(radius, curvature);
		}
	}
	if (CAM_NORMAL_MAPS && (materials_aux[em].w & 8u) != 0u && cam_map_present(em + CAM_MAP_NORMAL)) {
		let flipped = (tri.meta.x & 1u) != 0u && dot(tri.fn_v2.xyz, dir) > 0.0;
		// The map bends the normal the hit reports, even where that one faces away from the viewer and shading uses the triangle's.
		let mapped = cam_mapped_normal(tri, bary, uv, hit_normals(tri, bary, dir)[0], flipped, em, maps.normal);
		if (dot(mapped, dir) < 0.0) {
			cam_bend(s, mapped);
		}
	}
	if (CAM_NORMAL_MAPS && (*s).micro) {
		(*s).level.w = cam_probs(s, dot((*s).level.xyz, (*s).v)).diffuse;
	}
}

// cam_film returns the thin film at a hit: its factor, 0 without one, IOR and thickness.
fn cam_film(em: u32, maps: CamMaps) -> vec3<f32> {
	let f = bitcast<vec4<f32>>(materials_aux[em + 4u]);
	let factor = f.x * maps.film;
	let thickness = f.z + (f.w - f.z) * maps.film_thickness;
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
	var aniso = 0.0;
	if (CAM_LAYERED) {
		aniso = cam_coat(s).z;
	}
	var dv = 0.0;
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	let halfway = h_len2 > 1e-8;
	var h = n;
	if (halfway) {
		h = h_raw / sqrt(h_len2);
		ndoth = max(dot(n, h), 0.0);
		vdoth = clamp(dot(v, h), 0.0, 1.0);
		dv = cam_ggx(s, (*s).alpha, aniso, n, v, l, h, ndotl, ndotv, ndoth);
	}
	let f = cam_fresnel(s, vdoth);
	var taken = f.taken;
	var kd = (1.0 - (*s).metallic) * RQ_INV_PI;
	if (CAM_LAYERED) {
		kd = kd * (1.0 - (*s).trans) * (1.0 - cam_ss(s).w);
		if ((*s).film.x > 0.0 && kd > 0.0) {
			// takenDiffusely: the base also loses at least what the film reflects at the view angle.
			let view = cam_max3(specular_film_reflectance(cam_film_at(s, ndotv), (*s).dielectric));
			taken = taken + vec3<f32>(max(view - f.under_film, 0.0) * (*s).film.x);
		}
	}
	out.diffuse = (vec3<f32>(1.0) - taken) * (*s).base * kd;
	out.glossy = f.reflected * dv;
	if (CAM_LAYERED) {
		let sheen = cam_sheen(s);
		let sm = cam_max3(sheen.xyz);
		if (sm > 0.0 && halfway) {
			let scale = 1.0 - sm * max(material_sheen_albedo(ndotv, sheen.w), material_sheen_albedo(ndotl, sheen.w));
			out.diffuse = out.diffuse * scale + sheen.xyz * material_sheen_charlie(ndoth, ndotv, ndotl, sheen.w);
			out.glossy = out.glossy * scale;
		}
		let coat = cam_coat(s);
		if (coat.x > 0.0) {
			let atten = 1.0 - coat.x * cam_schlick(0.04, clamp(ndotv, 0.0, 1.0));
			out.diffuse = out.diffuse * atten;
			out.glossy = out.glossy * atten;
			if (halfway) {
				out.glossy = out.glossy + vec3<f32>(coat.x * cam_schlick(0.04, vdoth) * cam_ggx(s, cam_coat_alpha(coat.y), 0.0, n, v, l, h, ndotl, ndotv, ndoth));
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
	var coat = vec4<f32>(0.0);
	if (CAM_LAYERED) {
		coat = cam_coat(s);
	}
	if (CAM_LAYERED && coat.z != 0.0) {
		let ab = cam_aniso_alphas((*s).alpha, coat.z);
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
		pdf = pdf + p.coat * cam_ggx_reflect_pdf(ndoth, ndotv, cam_coat_alpha(coat.y));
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

// cam_sample_normal draws a microfacet normal of the lobe it names as seen from v: CAM_LOBE_SPECULAR, CAM_LOBE_COAT or CAM_LOBE_TRANSMISSION.
fn cam_sample_normal(s: ptr<function, CamVertex>, n: vec3<f32>, v: vec3<f32>, lobe: u32, u1: f32, u2: f32) -> vec3<f32> {
	let basis = build_basis(n);
	var t = basis[0];
	var b = basis[1];
	var alphas = vec2<f32>((*s).alpha);
	if (CAM_LAYERED) {
		let coat = cam_coat(s);
		if (lobe == CAM_LOBE_COAT) {
			alphas = vec2<f32>(cam_coat_alpha(coat.y));
		} else if (lobe == CAM_LOBE_SPECULAR && coat.z != 0.0) {
			alphas = cam_aniso_alphas((*s).alpha, coat.z);
			t = (*s).tangent;
			b = cross(n, t);
		}
	}
	return cam_visible_normal(n, v, t, b, alphas.x, alphas.y, u1, u2);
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
		layered_diffuse = cam_max3((*s).facet.xyz) > 0.0 || (*s).level.w > 0.0;
	}
	let nd = cam_valid_reflection((*s).fn_v, v, wp);
	if (layered_diffuse || !(cos_p > 0.02) || !(dot(v, ng) > 0.0) || !(sin_p > 1e-6)) {
		(*s).n = nd;
		return;
	}
	(*s).micro = true;
	(*s).facet = vec4<f32>(wp, 0.0);
	(*s).level = vec4<f32>(nd, 0.0);
	let area = cam_facet_areas(s, v);
	if (area.x + area.y > 0.0) {
		(*s).facet.w = area.x / (area.x + area.y);
	}
}

// cam_tangent_facet returns the normal of the microsurface's tangent facet and, last, the sine of the angle between the perturbed one and the surface.
fn cam_tangent_facet(s: ptr<function, CamVertex>) -> vec4<f32> {
	let x = (*s).facet.xyz - (*s).n * dot((*s).facet.xyz, (*s).n);
	let sin_p = length(x);
	return vec4<f32>(x * (-1.0 / sin_p), sin_p);
}

// cam_mirror is w reflected by the tangent facet.
fn cam_mirror(s: ptr<function, CamVertex>, w: vec3<f32>) -> vec3<f32> {
	let wt = cam_tangent_facet(s).xyz;
	return w - wt * (2.0 * dot(w, wt));
}

fn cam_facet_areas(s: ptr<function, CamVertex>, w: vec3<f32>) -> vec2<f32> {
	let wt = cam_tangent_facet(s);
	return vec2<f32>(max(dot(w, (*s).facet.xyz), 0.0), max(dot(w, wt.xyz), 0.0) * wt.w) / dot((*s).facet.xyz, (*s).n);
}

fn cam_escapes(s: ptr<function, CamVertex>, w: vec3<f32>) -> f32 {
	let z = dot(w, (*s).n);
	if (dot(w, (*s).facet.xyz) <= 0.0 || z <= 0.0) {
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
	if (dot(l, cam_tangent_facet(s).xyz) > 0.0) {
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
	var from_dir = l;
	var part = e.direct;
	let ways = select(1u, 2u, e.trapped > 0.0);
	for (var i = 0u; i < ways; i = i + 1u) {
		let c = dot((*s).facet.xyz, from_dir);
		if (part > 0.0 && c > 0.0) {
			sum = sum + cam_lobes(s, (*s).facet.xyz, vi, from_dir).glossy * (c * part);
		}
		from_dir = e.lt;
		part = e.trapped;
	}
	return sum;
}

fn cam_facet_pdf(s: ptr<function, CamVertex>, p: CamProbs, vi: vec3<f32>, l: vec3<f32>, e: CamExits) -> f32 {
	let g = cam_glossy_share(p);
	if (!(g > 0.0) || dot((*s).facet.xyz, vi) <= 0.0) {
		return 0.0;
	}
	var pdf = 0.0;
	var from_dir = l;
	var part = e.direct;
	let ways = select(1u, 2u, e.trapped > 0.0);
	for (var i = 0u; i < ways; i = i + 1u) {
		if (part > 0.0 && dot((*s).facet.xyz, from_dir) > 0.0) {
			pdf = pdf + cam_glossy_pdf(s, p, (*s).facet.xyz, vi, from_dir) * part;
		}
		from_dir = e.lt;
		part = e.trapped;
	}
	return pdf / g;
}

// cam_over is terminator.over.
fn cam_over(s: ptr<function, CamVertex>, l: vec3<f32>) -> bool {
	if ((*s).curved) {
		return dot((*s).n, l) > 0.0 && dot((*s).ng, l) > 0.0;
	}
	return dot(l, (*s).fn_v) > 0.0;
}

// cam_rises is terminator.rises.
fn cam_rises(s: ptr<function, CamVertex>, l: vec3<f32>) -> bool {
	let side = dot(l, (*s).fn_v);
	return (*s).curved && (side <= 0.0 || (side < RQ_TERMINATOR_SPAN && (*s).raised)) && cam_over(s, l);
}

// cam_micro_eval is microsurface.evalCos and, with CAM_EVAL_WHOLE, one random walk of the paths that reflect downward off the perturbed facet first (walk and walkEvalCos).
fn cam_micro_eval(s: ptr<function, CamVertex>, l: vec3<f32>, parts: u32, rng: ptr<function, u32>) -> vec3<f32> {
	var sum = vec3<f32>(0.0);
	let c = dot((*s).level.xyz, l);
	if (c > 0.0 && cam_over(s, l)) {
		sum = cam_lobes(s, (*s).level.xyz, (*s).v, l).diffuse * c;
	}
	if (CAM_GUIDES || CAM_SPLIT_SKY || CAM_SPECULAR_CUTS) {
		(*s).shown_diffuse = sum;
	}
	let e = cam_exits(s, l);
	if (parts == CAM_EVAL_DIFFUSE || !(e.direct > 0.0 || e.trapped > 0.0)) {
		return sum;
	}
	// The first two passes are the facet as v sees it and by way of the tangent facet, and the others the steps of the walk: one loop, so that the lobes are compiled into the shader once.
	let passes = select(2u, 17u, parts == CAM_EVAL_WHOLE);
	var vi = (*s).v;
	var w = vec3<f32>((*s).facet.w);
	for (var i = 0u; i < passes; i = i + 1u) {
		if (i == 1u) {
			vi = cam_mirror(s, vi);
			w = vec3<f32>(1.0 - (*s).facet.w);
		} else if (i > 1u) {
			if (i == 2u) {
				w = vec3<f32>(1.0);
				if (rng_f32(rng) < (*s).facet.w) {
					vi = (*s).v;
				}
			}
			let u = rng_f32(rng);
			let u1 = rng_f32(rng);
			let step = cam_facet_step(s, cam_probs(s, dot((*s).facet.xyz, vi)), vi, vec3<f32>(u, u1, rng_f32(rng)));
			if (!step.ok || step.up || step.refract) {
				break;
			}
			w = w * step.weight;
			vi = step.dir;
			if ((w.x < 1e-4 && w.y < 1e-4 && w.z < 1e-4) || !(dot((*s).facet.xyz, vi) > 0.0)) {
				break;
			}
		}
		if (w.x > 0.0 || w.y > 0.0 || w.z > 0.0) {
			sum = sum + w * cam_facet_light(s, vi, l, e);
		}
	}
	return sum;
}

fn cam_micro_pdf(s: ptr<function, CamVertex>, l: vec3<f32>) -> f32 {
	let e = cam_exits(s, l);
	var glossy = 0.0;
	var vi = (*s).v;
	var part = (*s).facet.w;
	let sides = select(1u, 2u, (*s).facet.w < 1.0);
	for (var i = 0u; i < sides; i = i + 1u) {
		if (part > 0.0) {
			glossy = glossy + cam_facet_pdf(s, cam_probs(s, dot((*s).facet.xyz, vi)), vi, l, e) * part;
		}
		vi = cam_mirror(s, vi);
		part = 1.0 - (*s).facet.w;
	}
	var diffuse = 0.0;
	let c = dot((*s).level.xyz, l);
	if (c > 0.0 && cam_over(s, l)) {
		diffuse = c * RQ_INV_PI;
	}
	return (*s).level.w * diffuse + (1.0 - (*s).level.w) * glossy;
}

// CamStep is one scattering off the perturbed facet: up leaves it above the surface toward dir, refract goes through it along microfacet normal dir, and otherwise dir is the direction the facet is lit from next, after the tangent facet sent the light back.
struct CamStep {
	dir: vec3<f32>,
	weight: vec3<f32>,
	ok: bool,
	up: bool,
	refract: bool,
}

fn cam_facet_step(s: ptr<function, CamVertex>, p: CamProbs, vi: vec3<f32>, u: vec3<f32>) -> CamStep {
	var r: CamStep;
	let g = cam_glossy_share(p);
	if (!(g > 0.0)) {
		return r;
	}
	let wp = (*s).facet.xyz;
	let choice = u.x * g;
	var lobe = CAM_LOBE_SPECULAR;
	if (choice < p.trans) {
		lobe = CAM_LOBE_TRANSMISSION;
	} else if (choice - p.trans >= p.spec) {
		lobe = CAM_LOBE_COAT;
	}
	let h = cam_sample_normal(s, wp, vi, lobe, u.y, u.z);
	if (lobe == CAM_LOBE_TRANSMISSION) {
		r.dir = h;
		r.weight = vec3<f32>(g / p.trans);
		r.ok = true;
		r.refract = true;
		return r;
	}
	let l = safe_norm(h * (2.0 * dot(vi, h)) - vi, wp);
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
		r.ok = dot(l, cam_tangent_facet(s).xyz) < 0.0;
		r.dir = -cam_mirror(s, l);
	}
	return r;
}

// ---- The BSDF at a vertex ----

// cam_eval_cos is all the light s sends toward its viewer per unit radiance from l, cosine included. parts is CAM_EVAL_WHOLE, CAM_EVAL_SAMPLED for what a sampled direction can reach, which leaves out the light a microsurface's random walk reflects, or for a microsurface CAM_EVAL_DIFFUSE.
fn cam_eval_cos(s: ptr<function, CamVertex>, l: vec3<f32>, parts: u32, rng: ptr<function, u32>) -> vec3<f32> {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return cam_micro_eval(s, l, parts, rng);
	}
	let ndotl = dot((*s).n, l);
	var f = vec3<f32>(0.0);
	if (ndotl > 0.0 && cam_over(s, l)) {
		let b = cam_lobes(s, (*s).n, (*s).v, l);
		f = (b.diffuse + b.glossy) * ndotl;
		if (CAM_GUIDES || CAM_SPECULAR_CUTS) {
			(*s).shown_diffuse = b.diffuse * ndotl;
		}
	} else if (CAM_GUIDES || CAM_SPECULAR_CUTS) {
		(*s).shown_diffuse = f;
	}
	if (CAM_LAYERED && cam_scatters_below(s)) {
		if ((*s).ss_wrap >= 0.0 || (ndotl < 0.0 && dot(l, (*s).fn_v) < 0.0)) {
			let sub = cam_ss(s).xyz * (material_subsurface_term(ndotl, (*s).ss_wrap) * RQ_INV_PI);
			f = f + sub;
			if (CAM_GUIDES || CAM_SPECULAR_CUTS) {
				(*s).shown_diffuse = (*s).shown_diffuse + sub;
			}
		}
	}
	return f;
}

// cam_scatters_below reports whether s has a subsurface lobe.
fn cam_scatters_below(s: ptr<function, CamVertex>) -> bool {
	return luminance3(cam_ss(s).xyz) > 0.0;
}

fn cam_pdf(s: ptr<function, CamVertex>, l: vec3<f32>) -> f32 {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return cam_micro_pdf(s, l);
	}
	let ndotl = dot((*s).n, l);
	let p = cam_probs(s, dot((*s).n, (*s).v));
	var pdf = 0.0;
	var below = 0.0;
	if (ndotl > 0.0 && dot((*s).n, (*s).v) > 0.0) {
		pdf = p.diffuse * ndotl * RQ_INV_PI + cam_glossy_pdf(s, p, (*s).n, (*s).v, l);
	}
	if (CAM_LAYERED && cam_scatters_below(s)) {
		below = p.sub * material_subsurface_term(ndotl, (*s).ss_wrap) * RQ_INV_PI;
	}
	if (CAM_SPLIT_SKY) {
		(*s).diffuse_pdf = p.diffuse * max(ndotl, 0.0) * RQ_INV_PI + below;
	}
	return pdf + below;
}

// cam_catches reports whether some lobe of s may reflect light from l.
fn cam_catches(s: ptr<function, CamVertex>, l: vec3<f32>) -> bool {
	let side = dot(l, (*s).fn_v);
	var c = dot((*s).n, l);
	if (CAM_NORMAL_MAPS && (*s).micro) {
		c = max(c, dot((*s).level.xyz, l));
	}
	if (c > 0.0 && cam_over(s, l)) {
		return true;
	}
	if (CAM_LAYERED && cam_scatters_below(s)) {
		let w = (*s).ss_wrap;
		return (w >= 0.0 && c > -w) || (w < 0.0 && c < 0.0 && side < 0.0);
	}
	return false;
}

// cam_leave returns pos moved off the surface to the side l leaves on.
fn cam_leave(pos: vec3<f32>, fn_v: vec3<f32>, bias: f32, l: vec3<f32>) -> vec3<f32> {
	return pos + fn_v * select(bias, -bias, dot(l, fn_v) < 0.0);
}

// cam_start returns the ray of q from a vertex at pos: surface.shadowRay and surface.settle. edge.way says whether its lift is clear.
fn cam_start(pos: vec3<f32>, fn_v: vec3<f32>, bias: f32, edge: RQEdge, q: CamRay) -> RQStart {
	if ((q.flags & CAM_RAY_RISES) != 0u) {
		if (edge.way > 0) {
			return rq_lifted(edge, pos, fn_v, q.dir, bias, q.limit);
		}
		if (dot(q.dir, fn_v) <= 0.0) {
			var hidden: RQStart;
			return hidden;
		}
	}
	return RQStart(cam_leave(pos, fn_v, bias, q.dir), q.dir, rq_close_bias(bias), q.limit, true);
}

// CamScatter is the direction a path goes on in. finish says what is still missing, which cam_gather adds with the code that light sampling uses.
struct CamScatter {
	dir: vec3<f32>,
	weight: vec3<f32>,
	pdf: f32,    // 0 for a direction light sampling could not have produced
	spread: f32, // the density FilterGlossy counts where pdf is 0
	finish: u32, // CAM_FINISH_*
	diffuse: bool,
	ok: bool,
	share: u32, // how much of the light arriving along dir the diffuse, sheen and subsurface lobes scatter, packed, with CAM_GUIDES or CAM_SPECULAR_CUTS
}

const CAM_FINISH_NONE: u32 = 0u;    // nothing
const CAM_FINISH_WEIGHT: u32 = 1u;  // the density and the weight
const CAM_FINISH_DIFFUSE: u32 = 2u; // the density, and the diffuse lobe of a microsurface
const CAM_FINISH_DENSITY: u32 = 3u; // the density
const CAM_FINISH_SPREAD: u32 = 4u;  // the density, which only FilterGlossy counts

// cam_pack keeps three values from 0 to 1 in 10 bits each.
fn cam_pack(v: vec3<f32>) -> u32 {
	let c = vec3<u32>(clamp(v, vec3<f32>(0.0), vec3<f32>(1.0)) * 1023.0 + vec3<f32>(0.5));
	return c.x | (c.y << 10u) | (c.z << 20u);
}

fn cam_unpack(v: u32) -> vec3<f32> {
	return vec3<f32>(vec3<u32>(v & 1023u, (v >> 10u) & 1023u, v >> 20u)) * (1.0 / 1023.0);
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

fn cam_effective_ior(ior: f32) -> f32 {
	return select(1.5, ior, ior > 0.0);
}

// CamRefraction is a path that enters s through microfacet normal h of the surface of normal n, seen from v.
struct CamRefraction {
	n: vec3<f32>,
	v: vec3<f32>,
	h: vec3<f32>,
	weight: vec3<f32>,
	coat_atten: f32,
	ok: bool,
}

// cam_scatter samples the direction a path leaves s in by the three numbers u.
fn cam_scatter(s: ptr<function, CamVertex>, u: vec3<f32>, rng: ptr<function, u32>) -> CamScatter {
	var r: CamScatter;
	var inner: CamRefraction;
	r.spread = 1e30;
	if (CAM_NORMAL_MAPS && (*s).micro) {
		r = cam_micro_scatter(s, u, &inner, rng);
	} else {
		let n = (*s).n;
		let v = (*s).v;
		let p = cam_probs(s, dot(n, v));
		if (p.diffuse + p.spec + p.coat + p.trans + p.sub <= 0.0) {
			return r;
		}
		let sheet = u.x - p.trans - p.sub;
		r.finish = CAM_FINISH_WEIGHT;
		if (CAM_LAYERED && u.x >= p.trans && u.x - p.trans < p.sub) {
			r.dir = cam_sample_sub(n, (*s).ss_wrap, u.y, u.z);
			r.diffuse = true;
		} else if (u.x >= p.trans && sheet < p.diffuse) {
			r.dir = sample_cosine_hemi(n, u.y, u.z);
			r.diffuse = true;
		} else {
			var lobe = CAM_LOBE_SPECULAR;
			if (CAM_GLASS && u.x < p.trans) {
				lobe = CAM_LOBE_TRANSMISSION;
			} else if (p.coat > 0.0 && sheet - p.diffuse >= p.spec) {
				lobe = CAM_LOBE_COAT;
			}
			let h = cam_sample_normal(s, n, v, lobe, u.y, u.z);
			if (lobe == CAM_LOBE_TRANSMISSION) {
				inner = CamRefraction(n, v, h, vec3<f32>(1.0 / p.trans), p.coat_atten, true);
			} else {
				r.dir = safe_norm(h * (2.0 * dot(v, h)) - v, n);
			}
		}
		r.ok = (CAM_LAYERED && p.sub > 0.0) || (dot(n, r.dir) > 0.0 && cam_over(s, r.dir));
	}
	if (CAM_GLASS && inner.ok) {
		// surface.transmissionWeight times the masking of the refracted direction.
		r.dir = cam_refract(inner.v, inner.h, 1.0 / cam_effective_ior(bitcast<f32>(materials_aux[(*s).material].y)));
		r.ok = dot(r.dir, (*s).fn_v) < 0.0 && !((*s).micro && dot(r.dir, (*s).n) >= 0.0);
		let f = cam_fresnel(s, clamp(dot(inner.v, inner.h), 0.0, 1.0));
		r.weight = inner.weight * (vec3<f32>(1.0) - f.taken) * (*s).base * ((1.0 - (*s).metallic) * (*s).trans * inner.coat_atten * cam_smith_g1(-dot(inner.n, r.dir), (*s).alpha));
		r.finish = CAM_FINISH_NONE;
	}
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

// cam_micro_scatter is microsurface.sample; a path that enters the surface goes to inner.
fn cam_micro_scatter(s: ptr<function, CamVertex>, u: vec3<f32>, inner: ptr<function, CamRefraction>, rng: ptr<function, u32>) -> CamScatter {
	var r: CamScatter;
	r.spread = 1e30;
	if (u.x < (*s).level.w) {
		r.dir = sample_cosine_hemi((*s).level.xyz, u.y, u.z);
		r.diffuse = true;
		r.share = cam_pack(vec3<f32>(1.0));
		r.finish = CAM_FINISH_DIFFUSE;
		r.ok = dot((*s).level.xyz, r.dir) > 0.0 && cam_over(s, r.dir);
		return r;
	}
	var vi = (*s).v;
	if (u.y >= (*s).facet.w) {
		vi = cam_mirror(s, vi);
	}
	var w = vec3<f32>(1.0 / (1.0 - (*s).level.w));
	var first = CAM_SET_GLOSSY;
	for (var i = 0u; i < 16u; i = i + 1u) {
		let p = cam_probs(s, dot((*s).facet.xyz, vi));
		let step = cam_facet_step(s, p, vi, cam_draw(first, 3u, rng));
		first = CAM_SET_NONE;
		if (!step.ok) {
			return r;
		}
		w = w * step.weight;
		if (step.refract) {
			*inner = CamRefraction((*s).facet.xyz, vi, step.dir, w, p.coat_atten, true);
			return r;
		}
		if (step.up) {
			var l = step.dir;
			if (rng_f32(rng) >= cam_escapes(s, l)) {
				if (dot(l, cam_tangent_facet(s).xyz) >= 0.0) {
					return r;
				}
				l = cam_mirror(s, l);
			}
			r.dir = l;
			r.weight = w * (*s).occlusion;
			r.ok = cam_over(s, l);
			r.finish = select(CAM_FINISH_SPREAD, CAM_FINISH_DENSITY, i == 0u);
			return r;
		}
		vi = step.dir;
		if ((w.x < 1e-4 && w.y < 1e-4 && w.z < 1e-4) || !(dot((*s).facet.xyz, vi) > 0.0)) {
			return r;
		}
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

// cam_leave_solid crosses, or reflects off, the inner side of a transmissive solid of material em, whose maps read maps: the returned pdf is 0 as neither direction could come from light sampling.
fn cam_leave_solid(em: u32, maps: CamMaps, n: vec3<f32>, fn_v: vec3<f32>, v: vec3<f32>, alpha: f32, rng: ptr<function, u32>) -> CamScatter {
	var r: CamScatter;
	let ior_raw = bitcast<f32>(materials_aux[em].y);
	let ior = cam_effective_ior(ior_raw);
	let u = cam_draw(CAM_SET_BSDF, 2u, rng);
	let basis = build_basis(n);
	let h = cam_visible_normal(n, v, basis[0], basis[1], alpha, alpha, u.x, u.y);
	let cos_i = dot(v, h);
	var reflects = cam_fresnel_dielectric(cos_i, 1.0 / ior);
	r.weight = vec3<f32>(1.0);
	let spec = bitcast<vec4<f32>>(materials_aux[em + 3u]) * maps.specular;
	let film = cam_film(em, maps);
	if (reflects < 1.0 && (film.x > 0.0 || any(spec != vec4<f32>(1.0)))) {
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
	if (cam_draw(CAM_SET_FRESNEL, 1u, rng).x < reflects) {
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
fn sample_area_light(l: RQLight, pos: vec3<f32>, u1: f32, u2: f32) -> ShapedSample {
	var res: ShapedSample;
	let u = 2.0 * u1 - 1.0;
	let v = 2.0 * u2 - 1.0;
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

// cam_light_class is the class of the surface the path last came to, and of the one it left while cam_lights_along looks along its ray.
var<private> cam_light_class: u32;

// CamLink is linkPath: cam_lights_along reads it to tell which lights with blockers the path's ray sees as light sampling does, past what does not block them.
struct CamLink {
	shadow_class: u32,
	out: vec3<f32>,
	inside: bool,
	refracted: bool,
	past: bool,
	source: u32,
	glass: u32,
}

var<private> cam_link: CamLink;

// cam_link_leave is linkPath.leave.
fn cam_link_leave(dir: vec3<f32>, bsdf_pdf: f32) {
	cam_link.refracted = bsdf_pdf == 0.0 && dot(dir, cam_link.out) < 0.0;
	if (cam_link.refracted) {
		cam_link.glass = cam_link.glass | cam_link.shadow_class;
		return;
	}
	cam_link.past = bsdf_pdf > 0.0 || !cam_link.inside;
	cam_link.source = cam_light_class;
	cam_link.glass = 0u;
}

// cam_cut_share is linkPath.diffuse, packed, with CAM_SPECULAR_CUTS.
var<private> cam_cut_share: u32;

// cam_uncut_share is uncutShare.
fn cam_uncut_share(cut: f32, diffuse: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(1.0) - (vec3<f32>(1.0) - diffuse) * cut;
}

// cam_lit_by reports whether a light that lights these classes lights that surface.
fn cam_lit_by(classes: u32) -> bool {
	return !CAM_LIGHT_LINKS || (classes & cam_light_class) != 0u;
}

// cam_light_hidden reports whether one of blockers hides a light at t along a ray that sees from start on.
fn cam_light_hidden(orig: vec3<f32>, dir: vec3<f32>, start: f32, t: f32, blockers: u32) -> bool {
	let size = max(abs(orig.x), max(abs(orig.y), abs(orig.z)));
	return cam_occluded(orig, dir, start, rq_shadow_reach(t, min(size * RQ_RAY_BIAS_SCALE, RQ_MAX_RAY_BIAS)), CAM_MASK_SHADOW, blockers);
}

// cam_lights_along is areaLightsAlong and shapedLightsAlong: the lights of finite size a sampled ray that sees from start on reaches before seen_to, weighted against light sampling when bsdf_pdf is the density it was sampled with.
fn cam_lights_along(orig: vec3<f32>, dir: vec3<f32>, start: f32, seen_to: f32, bsdf_pdf: f32) -> vec3<f32> {
	var total = vec3<f32>(0.0);
	let n_lights = params.counts.w;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0 || !cam_lit_by(l.links.x)) {
			continue;
		}
		// lightsPast: blockers of the light other than what the ray hit may hide it, and the hit may not.
		var blockers = 0u;
		var t_max = seen_to;
		if (CAM_SHADOW_LINKS && l.links.y != 0u && cam_link.past) {
			blockers = l.links.y;
			if (cam_link.refracted) {
				if ((cam_link.glass & blockers) == 0u && (l.links.x & cam_link.source) != 0u) {
					// lightLinks.carries: light sampling brought it straight through the glass.
					continue;
				}
				blockers = 0u;
			} else {
				t_max = 1e20;
			}
		}
		let kind = u32(l.pos_kind.w + 0.5);
		var t = 0.0;
		var light = vec3<f32>(0.0);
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
			t = along + select(-sqrt(half_sq), sqrt(half_sq), inside);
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
			light = l.color_range.xyz * view.weight * (intensity * w / (RQ_PI * view.radius * view.radius));
		} else if (kind == 3u) {
			let w = l.spot_area.z;
			let h = l.spot_area.w;
			let ldir = l.dir_intensity.xyz;
			let cos_emit = -dot(ldir, dir);
			if (w <= 0.0 || h <= 0.0 || cos_emit <= 1e-6) {
				continue;
			}
			let rel = orig - l.pos_kind.xyz;
			let height = dot(rel, ldir);
			t = height / cos_emit;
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
			light = l.color_range.xyz * (intensity / area * win * mis_w);
		} else {
			continue;
		}
		if (CAM_SPECULAR_CUTS) {
			light = light * cam_uncut_share(l.cookie_meta.w, cam_unpack(cam_cut_share));
			if (!(light.x > 0.0 || light.y > 0.0 || light.z > 0.0)) {
				continue;
			}
		}
		if (!(CAM_SHADOW_LINKS && blockers != 0u && cam_light_hidden(orig, dir, start, t, blockers))) {
			total = total + light;
		}
	}
	return total;
}

// What a pass of cam_gather samples, after the three kinds of light an RQLight can be.
const CAM_PASS_EMISSIVE: u32 = 4u;
const CAM_PASS_SKY: u32 = 5u;
const CAM_PASS_SCATTER: u32 = 6u;

// CamLight is a direction light sampling drew. light is the irradiance on a surface facing it over the density pdf it was sampled with, which stays 0 for a light no sampled direction can hit.
struct CamLight {
	dir: vec3<f32>,
	light: vec3<f32>,
	limit: f32,
	pdf: f32,
	open: bool, // so near that nothing fits between
	tri: u32,   // of an emissive surface, whose light is still to be multiplied by what it emits at bary
	bary: vec2<f32>,
}

// cam_light_toward samples light l of the kind from the two numbers u.
fn cam_light_toward(l: RQLight, kind: u32, pos: vec3<f32>, bias: f32, u: vec3<f32>) -> CamLight {
	var c: CamLight;
	c.light = l.color_range.xyz * l.dir_intensity.w;
	c.limit = 1e20;
	if (kind == 0u) {
		c.dir = -l.dir_intensity.xyz;
		if (l.spot_area.z > 0.0) {
			let axis = c.dir;
			let cos_max = cos(0.5 * min(l.spot_area.z, RQ_PI));
			let cos_t = 1.0 - u.x * (1.0 - cos_max);
			let sin_t = sqrt(max(1.0 - cos_t * cos_t, 0.0));
			let phi = 2.0 * RQ_PI * u.y;
			let basis = build_basis(axis);
			c.dir = safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + axis * cos_t, axis);
		}
		return c;
	}
	if (kind == 3u || l.spot_area.w > 0.0) {
		var g: ShapedSample;
		if (kind != 3u) {
			g = sample_sphere_light(l, pos, u.x, u.y);
		} else if (l.cookie_meta.z > 0.0) {
			g = sample_spread_light(l, pos, u.x, u.y);
		} else {
			g = sample_area_light(l, pos, u.x, u.y);
		}
		c.dir = g.to_light;
		c.light = c.light * g.weight;
		c.pdf = g.pdf;
		c.limit = rq_shadow_reach(g.dist, bias);
		return c;
	}
	let delta = l.pos_kind.xyz - pos;
	let dist_sq = dot(delta, delta);
	if (dist_sq <= 1e-12) {
		c.light = vec3<f32>(0.0);
		return c;
	}
	let dist = sqrt(dist_sq);
	c.dir = delta / dist;
	c.light = c.light * point_atten(dist_sq, l.color_range.w);
	if (kind == 2u) {
		let cone = clamp(dot(-l.dir_intensity.xyz, c.dir) * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
		c.light = c.light * eval_spot_cookie(l, pos) * (cone * cone);
	}
	c.limit = rq_shadow_reach(dist, bias);
	return c;
}

// cam_emissive_toward samples a point of the emissive surfaces by the three numbers u.
fn cam_emissive_toward(pos: vec3<f32>, bias: f32, u: vec3<f32>) -> CamLight {
	var c: CamLight;
	var lo = 0u;
	var hi = params.extra.x - 1u;
	while (lo < hi) {
		let mid = (lo + hi) >> 1u;
		if (emissives[mid].y < u.x) {
			lo = mid + 1u;
		} else {
			hi = mid;
		}
	}
	let et = emissives[lo];
	c.tri = u32(et.x + 0.5);
	let tri = tris[c.tri];
	let su0 = sqrt(u.y);
	let b1 = u.z * su0;
	c.bary = vec2<f32>(b1, su0 - b1);
	let delta = tri.v0_u0.xyz + tri.e1_v0.xyz * c.bary.x + tri.e2_area.xyz * c.bary.y - pos;
	let dist_sq = dot(delta, delta);
	if (dist_sq < 1e-6) {
		return c;
	}
	let dist = sqrt(dist_sq);
	c.dir = delta / dist;
	var cos_emit = -dot(tri.fn_v2.xyz, c.dir);
	if ((tri.meta.x & 1u) != 0u) {
		cos_emit = abs(cos_emit);
	}
	if (cos_emit <= 0.0) {
		return c;
	}
	c.limit = rq_emitter_reach(tri, dist, bias);
	c.open = c.limit <= 0.0;
	let pdf_a = max(et.z, 1e-12);
	c.light = vec3<f32>(cos_emit / max(dist_sq, 1e-4) / pdf_a);
	c.pdf = pdf_a * dist_sq / cos_emit;
	return c;
}

// CamRay is a ray to trace from a path vertex and what it brings to the film unless something hides its end.
struct CamRay {
	dir: vec3<f32>,
	limit: f32,
	light: vec3<f32>,
	flags: u32, // what it sees, and CAM_RAY_*
	blockers: u32, // the classes of surfaces that can hide its end, 0 for all, with CAM_SHADOW_LINKS
	share: u32, // how much of light the diffuse, sheen and subsurface lobes of the path's guide surface scatter, packed, with CAM_GUIDES
}

const CAM_RAY_RISES: u32 = 0x100u; // see cam_rises
const CAM_RAY_OPEN: u32 = 0x200u;  // nothing can hide its end
const CAM_RAY_SKY: u32 = 0x400u;   // it looks for the sky

// cam_rays are the rays that wait at a path vertex, CAM_RAYS of 24 bytes, or 32 with CAM_SHADOW_LINKS, for each invocation from cam_rays_at on. They are in workgroup memory because a driver tries to keep a private array in registers, and few and packed because the driver keeps the stacks of the rays it traces there too: the more they take, the fewer invocations run at a time.
var<workgroup> cam_rays: array<vec2<u32>, CAM_WORKGROUP_RAYS>;
var<private> cam_rays_at: u32;

fn cam_outward(v: vec2<f32>) -> vec2<f32> {
	return (vec2<f32>(1.0) - abs(v.yx)) * select(vec2<f32>(-1.0), vec2<f32>(1.0), v >= vec2<f32>(0.0));
}

// cam_hold_ray puts q at place i of cam_rays: its direction on an octahedron in 2^-23 steps, each half with some of the flags above it, and its light as three numbers of 18 bits with the exponent of the largest.
fn cam_hold_ray(i: u32, q: CamRay) {
	let at = cam_rays_at + CAM_RAY_VEC2S * i;
	var o = q.dir.xy / (abs(q.dir.x) + abs(q.dir.y) + abs(q.dir.z));
	if (q.dir.z < 0.0) {
		o = cam_outward(o);
	}
	cam_rays[at] = vec2<u32>(round((o + vec2<f32>(1.0)) * 8388608.0)) | (vec2<u32>(q.flags, q.flags >> 7u) << vec2<u32>(25u));
	let e = max(bitcast<u32>(max(q.light.x, max(q.light.y, q.light.z))) >> 23u, 18u);
	let l = min(vec3<u32>(round(q.light * bitcast<f32>((271u - e) << 23u))), vec3<u32>(0x3ffffu));
	cam_rays[at + 1u] = vec2<u32>(l.x | (l.y << 18u), (l.y >> 14u) | (l.z << 4u) | (e << 22u));
	cam_rays[at + 2u] = vec2<u32>(bitcast<u32>(q.limit), q.share);
	if (CAM_SHADOW_LINKS) {
		cam_rays[at + CAM_RAY_VEC2S - 1u] = vec2<u32>(q.blockers, 0u);
	}
}

fn cam_held_ray(i: u32) -> CamRay {
	let at = cam_rays_at + CAM_RAY_VEC2S * i;
	let a = cam_rays[at];
	let b = cam_rays[at + 1u];
	let c = cam_rays[at + 2u];
	var blockers = 0u;
	if (CAM_SHADOW_LINKS) {
		blockers = cam_rays[at + CAM_RAY_VEC2S - 1u].x;
	}
	let o = vec2<f32>(a & vec2<u32>(0x1ffffffu)) / 8388608.0 - vec2<f32>(1.0);
	var dir = vec3<f32>(o, 1.0 - abs(o.x) - abs(o.y));
	if (dir.z < 0.0) {
		dir = vec3<f32>(cam_outward(o), dir.z);
	}
	let light = vec3<f32>(vec3<u32>(b.x & 0x3ffffu, (b.x >> 18u) | ((b.y & 15u) << 14u), (b.y >> 4u) & 0x3ffffu)) * bitcast<f32>(((b.y >> 22u) - 17u) << 23u);
	return CamRay(normalize(dir), bitcast<f32>(c.x), light, (a.x >> 25u) | ((a.y >> 25u) << 7u), blockers, c.y);
}

// CamPath is how the path arrives at a vertex.
struct CamPath {
	throughput: vec3<f32>,
	guided: bool, // it has left its guide surface, whose diffuse lobes' share of its light is guide_share, packed
	guide_share: u32,
	blurred: bool, // it has left a surface in a direction that many others share its light with, with CAM_PICK_LIGHT
}

// cam_picks reports whether l is one of the lamps a blurred path picks from: those a sampled ray cannot hit, but for the sun and its like.
fn cam_picks(l: RQLight) -> bool {
	let kind = u32(l.pos_kind.w + 0.5);
	return (kind == 1u || kind == 2u) && !(l.spot_area.w > 0.0);
}

// CamLamps picks one of the lamps of a blurred path's vertex, with CAM_PICK_LIGHT: each comes up by what it would bring, as if nothing stood before it, with CAM_PICKED_FLOOR of the picks shared alike. lampPick does the same.
struct CamLamps {
	ray: CamRay,
	u: f32, // what is left of the number that picks
	alike: bool,
	gives: f32, // by the one picked
	total: f32, // by all of them
	count: f32,
	place: u32, // among cam_rays
}

// cam_lamps_take offers ray to the pick.
fn cam_lamps_take(l: ptr<function, CamLamps>, ray: CamRay) {
	let gives = cam_max3(ray.light);
	(*l).total = (*l).total + gives;
	(*l).count = (*l).count + 1.0;
	let p = select(gives / (*l).total, 1.0 / (*l).count, (*l).alike);
	if ((*l).u < p) {
		(*l).ray = ray;
		(*l).gives = gives;
		(*l).u = (*l).u / p;
	} else {
		(*l).u = ((*l).u - p) / (1.0 - p);
	}
}

// CamGather is what cam_gather leaves to cam_trace_rays: the first count of cam_rays, the pass to go on with once they are traced, or 0 after the last, and then how the path goes on.
struct CamGather {
	count: u32,
	from_pass: u32,
	next: CamScatter,
}

// cam_gather samples every light, one point of the emissive surfaces, the sky with sky_on, and with scatters the direction the path goes on in: directLight, environmentLight and surface.sample, from pass from_pass on. What they bring goes to cam_rays.
//
// It is one loop on purpose, and traces no ray on purpose. A driver compiles a copy of the shader's functions for every place that calls them, and the lobes and their densities are most of the shader, so each pass draws its numbers and its direction on its own and shares the rest with the others. And a ray query takes a good fifth of the registers a shader can have, which the vertex, the lobes and the path need as well: when they run out the driver spills them to memory and compiles the shader again, two or three times. AMD's took 16 s for the shader that had a copy per kind of light and traced each ray in place.
fn cam_gather(pos: vec3<f32>, s: ptr<function, CamVertex>, path: CamPath, from_pass: u32, at_end: bool, sky_on: bool, scatters: bool, rng: ptr<function, u32>) -> CamGather {
	var g: CamGather;
	if (CAM_MORE_RAYS && from_pass > 0u) {
		// The first of them holds what those before brought.
		g.count = 1u;
	}
	let n_lights = params.counts.w;
	var lamps: CamLamps;
	for (var i = from_pass; i < n_lights + 3u; i = i + 1u) {
		var kind = CAM_PASS_SCATTER;
		var set = CAM_SET_BSDF;
		var draws = 3u;
		if (i < n_lights) {
			if (lights[i].dir_intensity.w <= 0.0 || !cam_lit_by(lights[i].links.x)) {
				continue;
			}
			kind = u32(lights[i].pos_kind.w + 0.5);
			set = CAM_SET_LIGHT + i;
			draws = select(0u, 2u, kind == 3u || select(lights[i].spot_area.w, lights[i].spot_area.z, kind == 0u) > 0.0);
		} else if (i == n_lights) {
			if (params.extra.x == 0u) {
				continue;
			}
			kind = CAM_PASS_EMISSIVE;
			set = CAM_SET_EMISSIVE;
		} else if (i == n_lights + 1u) {
			if (!(CAM_ENVIRONMENT && sky_on)) {
				continue;
			}
			kind = CAM_PASS_SKY;
			set = CAM_SET_ENVIRONMENT;
		} else if (!scatters) {
			continue;
		}
		let lamp = CAM_PICK_LIGHT && path.blurred && i < n_lights && cam_picks(lights[i]);
		if (CAM_MORE_RAYS && kind != CAM_PASS_SCATTER && !(lamp && lamps.count > 0.0) && g.count + select(1u, 2u, CAM_SPLIT_SKY && kind == CAM_PASS_SKY) > CAM_RAYS) {
			g.from_pass = i;
			break;
		}
		let u = cam_draw(set, draws, rng);

		var c: CamLight;
		if (kind == CAM_PASS_SCATTER) {
			g.next = cam_scatter(s, u, rng);
			if (!g.next.ok || g.next.finish == CAM_FINISH_NONE || (!CAM_FILTER_GLOSSY && g.next.finish == CAM_FINISH_SPREAD)) {
				break;
			}
			c.dir = g.next.dir;
		} else {
			if (kind == CAM_PASS_EMISSIVE) {
				c = cam_emissive_toward(pos, (*s).bias, u);
			} else if (CAM_ENVIRONMENT && kind == CAM_PASS_SKY) {
				let d = cam_environment_sample(pos, u);
				c.dir = d.xyz;
				c.pdf = d.w;
				c.limit = 1e20;
				if (d.w > 0.0 && cam_finite(d.w)) {
					c.light = vec3<f32>((*s).occlusion / d.w);
				}
			} else {
				c = cam_light_toward(lights[i], kind, pos, (*s).bias, u);
			}
			if (!(c.light.x > 0.0 || c.light.y > 0.0 || c.light.z > 0.0) || !cam_catches(s, c.dir)) {
				continue;
			}
		}

		// The density of the lobes, which weighs light sampling against them.
		let sampled = !at_end || kind >= CAM_PASS_SKY;
		var pdf = 0.0;
		if (kind == CAM_PASS_SCATTER || (c.pdf > 0.0 && sampled)) {
			pdf = cam_pdf(s, c.dir);
		}
		if (kind == CAM_PASS_SCATTER && g.next.finish >= CAM_FINISH_DENSITY) {
			if (g.next.finish == CAM_FINISH_DENSITY) {
				g.next.pdf = pdf;
				g.next.ok = pdf > 0.0 && cam_finite(pdf);
			} else if (pdf > 0.0) {
				g.next.spread = pdf;
			}
			break;
		}

		var parts = CAM_EVAL_SAMPLED;
		if (kind == CAM_PASS_SCATTER) {
			if (g.next.finish == CAM_FINISH_DIFFUSE) {
				parts = CAM_EVAL_DIFFUSE;
			}
		} else if (!(c.pdf > 0.0 && sampled)) {
			parts = CAM_EVAL_WHOLE;
		}
		var f = cam_eval_cos(s, c.dir, parts, rng);
		if (kind == CAM_PASS_SCATTER) {
			g.next.pdf = pdf;
			if (g.next.finish == CAM_FINISH_DIFFUSE) {
				g.next.weight = f * (RQ_PI / ((*s).level.w * dot((*s).level.xyz, c.dir)) * (*s).occlusion);
				break;
			}
			g.next.weight = f * ((*s).occlusion / max(pdf, 1e-30));
			g.next.ok = pdf > 0.0;
			if (CAM_GUIDES || CAM_SPECULAR_CUTS) {
				g.next.share = cam_pack(cam_share((*s).shown_diffuse, f));
			}
			break;
		}

		if (CAM_SPECULAR_CUTS && i < n_lights) {
			f = f * cam_uncut_share(lights[i].cookie_meta.w, cam_share((*s).shown_diffuse, f));
		}
		if (c.pdf > 0.0 && sampled) {
			c.light = c.light * cam_power_heuristic(c.pdf, pdf);
		}
		var ray: CamRay;
		ray.dir = c.dir;
		ray.limit = c.limit;
		ray.flags = CAM_MASK_SHADOW;
		if (CAM_SHADOW_LINKS && i < n_lights) {
			ray.blockers = lights[i].links.y;
		}
		if (c.open) {
			ray.flags = ray.flags | CAM_RAY_OPEN;
		} else if (cam_rises(s, c.dir)) {
			ray.flags = ray.flags | CAM_RAY_RISES;
		}
		if (CAM_ENVIRONMENT && kind == CAM_PASS_SKY) {
			// The sky counts where the path's own next ray would reach it.
			ray.flags = (ray.flags & CAM_RAY_RISES) | CAM_RAY_SKY | select(select(CAM_MASK_CAMERA, CAM_MASK_SHADOW, at_end), CAM_MASK_DIFFUSE, CAM_RAY_FLAGS || CAM_SPLIT_SKY);
			c.light = c.light * eval_sky(c.dir);
		} else if (kind == CAM_PASS_EMISSIVE) {
			c.light = c.light * cam_emission(tris[c.tri], c.bary);
		}
		ray.light = f * c.light;
		if (kind == CAM_PASS_EMISSIVE) {
			ray.light = clamp_rad(ray.light, RQ_MAX_SAMPLE_CLAMP);
		}
		ray.light = path.throughput * ray.light;
		if (!(ray.light.x > 0.0 || ray.light.y > 0.0 || ray.light.z > 0.0)) {
			continue;
		}
		if (CAM_GUIDES) {
			ray.share = path.guide_share;
			if (!path.guided) {
				ray.share = cam_pack(cam_share((*s).shown_diffuse, f));
			}
		}
		if (lamp) {
			if (lamps.count == 0.0) {
				let u_lamp = cam_draw(CAM_SET_LIGHT_TREE, 1u, rng).x;
				lamps.alike = u_lamp < CAM_PICKED_FLOOR;
				lamps.u = select((u_lamp - CAM_PICKED_FLOOR) / (1.0 - CAM_PICKED_FLOOR), u_lamp / CAM_PICKED_FLOOR, lamps.alike);
				lamps.place = g.count;
				g.count = g.count + 1u;
			}
			cam_lamps_take(&lamps, ray);
			continue;
		}
		if (CAM_SPLIT_SKY && kind == CAM_PASS_SKY) {
			// Glossy lobes see it by a ray of their own.
			let part = cam_share(cam_diffuse_rays(s, c.dir, f, pdf), f);
			var glossy = ray;
			glossy.flags = glossy.flags ^ (CAM_MASK_DIFFUSE | CAM_MASK_GLOSSY);
			glossy.light = ray.light * (vec3<f32>(1.0) - part);
			cam_hold_ray(g.count, glossy);
			g.count = g.count + 1u;
			ray.light = ray.light * part;
		}
		cam_hold_ray(g.count, ray);
		g.count = g.count + 1u;
	}
	if (CAM_PICK_LIGHT && lamps.count > 0.0) {
		lamps.ray.light = lamps.ray.light / (CAM_PICKED_FLOOR / lamps.count + (1.0 - CAM_PICKED_FLOOR) * lamps.gives / lamps.total);
		cam_hold_ray(lamps.place, lamps.ray);
	}
	return g;
}

// CamSeen is what the rays bring, each sum with its diffuse part, and where the path goes on from.
struct CamSeen {
	direct: vec3<f32>, // from the lights and the emissive surfaces
	direct_diffuse: vec3<f32>,
	sky: vec3<f32>,
	sky_diffuse: vec3<f32>,
	last: bool, // the end of the path's own ray is in sight
	orig: vec3<f32>,
	start: f32,
	goes_on: bool,
}

// cam_trace_rays traces the first count of cam_rays from a vertex at pos, at bary of triangle tri, and then, with goes_on, next, the path's own.
fn cam_trace_rays(pos: vec3<f32>, fn_v: vec3<f32>, bias: f32, tri: u32, bary: vec2<f32>, count: u32, goes_on: bool, next: CamRay) -> CamSeen {
	var seen: CamSeen;
	var edge: RQEdge; // only its lift and its way
	let rays = count + select(0u, 1u, goes_on);
	var i = 0u;
	while (i < rays) {
		var q = next;
		if (i < count) {
			q = cam_held_ray(i);
		}
		// The first ray that rises over the edge needs to know whether the lift there is clear.
		let lifts = (q.flags & CAM_RAY_RISES) != 0u && edge.way == 0;
		var ray: RQStart;
		var mask = q.flags & 0xffu;
		if (lifts) {
			edge.lift = rq_lift(tris[tri], pos, bary, fn_v);
			let h = length(edge.lift);
			mask = CAM_MASK_SHADOW;
			ray.orig = pos + fn_v * bias;
			ray.dir = edge.lift / max(h, 1e-30);
			ray.limit = h;
			ray.ok = h > 0.0;
		} else {
			ray = cam_start(pos, fn_v, bias, edge, q);
		}
		var hidden = !ray.ok;
		if (ray.ok && (lifts || (q.flags & CAM_RAY_OPEN) == 0u)) {
			hidden = cam_occluded(ray.orig, ray.dir, ray.start, ray.limit, mask, select(q.blockers, 0u, lifts));
		}
		if (lifts) {
			edge.way = select(1, -1, hidden);
			continue;
		}
		if (i == count) {
			seen.orig = ray.orig;
			seen.start = ray.start;
			seen.goes_on = ray.ok;
			seen.last = ray.ok && !hidden;
		} else if (!hidden) {
			if (CAM_ENVIRONMENT && (q.flags & CAM_RAY_SKY) != 0u) {
				seen.sky = seen.sky + q.light;
				seen.sky_diffuse = seen.sky_diffuse + q.light * cam_unpack(q.share);
			} else {
				seen.direct = seen.direct + q.light;
				seen.direct_diffuse = seen.direct_diffuse + q.light * cam_unpack(q.share);
			}
		}
		i = i + 1u;
	}
	return seen;
}

// cam_hit_emission is the part of e, the light a surface a path reaches emits, that its front sends back along the path, weighted against light sampling.
fn cam_hit_emission(tri: RQTri, emitted: vec3<f32>, dir: vec3<f32>, t: f32, bsdf_pdf: f32) -> vec3<f32> {
	if (dot(tri.fn_v2.xyz, dir) > 0.0 && (materials_aux[cam_material(tri.meta.y)].w & 1u) == 0u) {
		return vec3<f32>(0.0);
	}
	var e = emitted;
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

// CamFound is what cam_emitters_along finds: the emission it meets and how far the ray sees.
struct CamFound {
	light: vec3<f32>,
	reach: f32,
}

// cam_emitters_along is emittersAlong without the lights: a sampled direction takes the emitter shadow rays would find unoccluded, since those are what light sampling is weighed against, and with CAM_STRAYS, strayEmitters, those before it that cast no shadow, at most 16 of them.
fn cam_emitters_along(orig: vec3<f32>, dir: vec3<f32>, start: f32, bsdf_pdf: f32) -> CamFound {
	var f: CamFound;
	f.reach = 1e20;
	var from_t = start;
	let rays = select(1u, 17u, CAM_STRAYS);
	for (var i = 0u; i < rays && from_t < f.reach; i = i + 1u) {
		let h = cam_trace(orig, dir, from_t, f.reach, select(CAM_MASK_STRAY, CAM_MASK_SHADOW, i == 0u));
		if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
			if (i == 0u) {
				continue;
			}
			break;
		}
		let tri = tris[h.instance_custom_data + h.primitive_index];
		if (i == 0u) {
			f.reach = h.t;
		} else {
			from_t = h.t + max(rq_close_bias(rq_ray_bias(tri, h.t)), h.t * 1e-5);
		}
		if (tri.meta.y != RQ_NONE_U32 && (materials_aux[tri.meta.y * 6u + 3u].w & 8u) == 0u) {
			f.light = f.light + cam_hit_emission(tri, cam_emission(tri, h.barycentrics), dir, h.t, bsdf_pdf);
		}
	}
	return f;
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
	let u = cam_draw(CAM_SET_LENS, 2u, rng);
	let radius = sqrt(u.x);
	let t = u.y;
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

// What PassDenoise records at a pixel: the diffuse light and its squared luminance, the color of the diffuse lobes and the samples that reached a guide surface, the color of the rest and the squared luminance of its light, and normal and distance. See denoiseGuides in denoise_guides.go for its terms.
const CAM_GUIDE_DIFFUSE: u32 = 0u;
const CAM_GUIDE_ALBEDO: u32 = 1u;
const CAM_GUIDE_SPECULAR: u32 = 2u;
const CAM_GUIDE_NORMAL: u32 = 3u;

// cam_guides are the sums over the samples. They start from the film's and go back to it at the end, so how the samples are split into dispatches, which depends on how long those take, does not change how the sums round. With CAM_SUMS_IN_FILM, where the lobes of a normal map's microsurface and of layered materials leave no registers for them, each sample adds to the film itself.
var<private> cam_guides: array<vec4<f32>, CAM_GUIDE_VEC4S>;
var<private> cam_guides_at: u32;

fn cam_guide(i: u32, v: vec4<f32>) {
	if (CAM_SUMS_IN_FILM) {
		output[cam_guides_at + i] = output[cam_guides_at + i] + v;
	} else {
		cam_guides[i] = cam_guides[i] + v;
	}
}

@compute @workgroup_size(8, 8)
fn render_camera_full(@builtin(global_invocation_id) gid: vec3<u32>) {
	let tile = bitcast<vec4<u32>>(work[CAM_WORK_TILE]);
	if (gid.x >= tile.z || gid.y >= tile.w) {
		return;
	}
	cam_rays_at = CAM_RAY_VEC2S * CAM_RAYS * (8u * (gid.y & 7u) + (gid.x & 7u));
	let fw = work[CAM_WORK_IMAGE].x;
	let fh = work[CAM_WORK_IMAGE].y;
	let pixel = (tile.y + gid.y) * u32(fw + 0.5) + tile.x + gid.x;
	let slice = bitcast<vec4<u32>>(work[CAM_WORK_SLICE]);
	let max_bounces = params.counts.z;
	let direct_only = (params.extra.y & 64u) != 0u;
	let sky_lights = (params.extra.y & 2u) != 0u || params.ambient.x != 0.0 || params.ambient.y != 0.0 || params.ambient.z != 0.0;

	let film = CAM_FILM_VEC4S * pixel;
	cam_guides_at = film + CAM_FILM_VEC4S - CAM_GUIDE_VEC4S;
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
	}
	if (s >= last) {
		return;
	}
	if (CAM_GUIDES && !CAM_SUMS_IN_FILM) {
		for (var i = 0u; i < CAM_GUIDE_VEC4S; i = i + 1u) {
			cam_guides[i] = output[cam_guides_at + i];
		}
	}
	var settled = false;

	var guided = false;                // the path has left its guide surface
	var guide_share = 0u;                // packed, the diffuse lobes' share of what it brings back from there, and until then what the smooth surfaces before it let through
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
	var blurred = false;
	var diffused = false;
	var seen = CAM_MASK_CAMERA; // what the path's current ray sees
	var depth = 0u;
	var vertex = vec3<f32>(0.0); // the surface the ray comes from, as light sampling saw it, with CAM_PORTALS
	var from_pass = 0u; // above 0, the same hit is shaded again for the lights cam_rays had no room for, with CAM_MORE_RAYS
	var hit = false;
	var hit_at = vec3<f32>(0.0); // barycentrics, distance
	var hit_tri = 0u;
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
					cam_guide(CAM_GUIDE_DIFFUSE, vec4<f32>(lit_diffuse, ld * ld));
					cam_guide(CAM_GUIDE_SPECULAR, vec4<f32>(0.0, 0.0, 0.0, lr * lr));
				}
				let before = output[film].xyz;
				let sum = before + radiance;
				s = s + 1u;
				output[film] = vec4<f32>(sum, output[film].w);
				if (CAM_ADAPTIVE) {
					let n = f32(s);
					var m2 = output[film + 1u].xyz;
					var stable = output[film + 1u].w > 0.5;
					let mean = sum / n;
					if (s > 1u) {
						m2 = m2 + (radiance - before / (n - 1.0)) * (radiance - mean);
					}
					if (s >= 16u && (s & 7u) == 0u) {
						let allowed = work[CAM_WORK_SLICE].w * max(abs(mean), vec3<f32>(1e-4));
						let calm = all(m2 <= allowed * allowed * (n * (n - 1.0)));
						settled = calm && stable;
						stable = calm;
					}
					output[film + 1u] = vec4<f32>(m2, select(0.0, 1.0, stable));
					if (settled) {
						break;
					}
				}
			}
			if (s >= last) {
				break;
			}
			started = true;
			rng = rng_init(params.extra.z, pixel, s);
			cam_sobol_start(params.extra.z, pixel, s);
			let jitter = cam_draw(CAM_SET_PIXEL, 2u, &rng);
			let ndc = vec2<f32>(2.0 * (f32(tile.x + gid.x) + jitter.x) / fw - 1.0, 1.0 - 2.0 * (f32(tile.y + gid.y) + jitter.y) / fh);
			orig = cam_transform_point_inv_vp(vec3<f32>(ndc, 0.0));
			dir = safe_norm(cam_transform_point_inv_vp(vec3<f32>(ndc, 1.0)) - orig, vec3<f32>(0.0, 0.0, -1.0));
			if (CAM_LENS) {
				cam_lens(&orig, &dir, &rng);
			}
			radiance = vec3<f32>(0.0);
			throughput = vec3<f32>(1.0);
			bsdf_pdf = 0.0;
			blurred = false;
			diffused = false;
			seen = CAM_MASK_CAMERA;
			depth = 0u;
			start = 0.0;
			alive = true;
			cam_filter_start();
			cam_cut_share = 0u;
			if (CAM_SHADOW_LINKS) {
				cam_link.past = false;
				cam_link.glass = 0u;
			}
			if (CAM_GUIDES) {
				guided = false;
				guide_share = cam_pack(vec3<f32>(1.0));
				travelled = 0.0;
				lit_diffuse = vec3<f32>(0.0);
			}
		}

		// The path ends here unless it scatters below.
		alive = false;
		cam_vertex(depth + 1u);
		let again = CAM_MORE_RAYS && from_pass > 0u;
		if (!again) {
			let h = cam_trace(orig, dir, start, 1e20, seen);
			hit = h.kind != RAY_QUERY_INTERSECTION_NONE;
			hit_at = vec3<f32>(h.barycentrics, h.t);
			hit_tri = h.instance_custom_data + h.primitive_index;
		}
		var emitters_found = false;
		if (depth > 0u && !again) {
			var found: CamFound;
			found.reach = select(1e20, hit_at.z, hit);
			if (CAM_SHADOW_VIEW && bsdf_pdf > 0.0) {
				found = cam_emitters_along(orig, dir, start, bsdf_pdf);
				emitters_found = true;
			}
			if (CAM_SHADOW_LINKS) {
				cam_link_leave(dir, bsdf_pdf);
			}
			var c = found.light + cam_lights_along(orig, dir, start, found.reach, bsdf_pdf);
			c = cam_limit(throughput * c, depth > 1u, diffused);
			radiance = radiance + c;
			if (CAM_GUIDES && guided) {
				lit_diffuse = lit_diffuse + c * cam_unpack(guide_share);
			}
		}
		if (!hit) {
			if (CAM_GUIDES && !guided) {
				cam_guide(CAM_GUIDE_SPECULAR, vec4<f32>(cam_unpack(guide_share), 0.0));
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
					lit_diffuse = lit_diffuse + c * cam_unpack(guide_share);
				}
			}
			continue;
		}
		let tri = tris[hit_tri];
		if (tri.meta.y == RQ_NONE_U32) {
			continue;
		}
		let em = cam_material(tri.meta.y);
		if (CAM_LIGHT_LINKS) {
			cam_light_class = materials_aux[tri.meta.y * 6u + 5u].z;
		}
		if (CAM_SHADOW_LINKS) {
			cam_link.shadow_class = materials_aux[tri.meta.y * 6u + 5u].w;
			cam_link.out = tri.fn_v2.xyz * -sign(dot(tri.fn_v2.xyz, dir));
			cam_link.inside = CAM_GLASS && dot(tri.fn_v2.xyz, dir) > 0.0 && (materials_aux[em].w & 17u) == 16u;
		}
		if (!again) {
			orig = orig + dir * hit_at.z;
		}
		let pos = orig; // no register for a second one
		let norms = hit_normals(tri, hit_at.xy, dir);
		let back_face = dot(tri.fn_v2.xyz, dir) > 0.0;
		var vx: CamVertex;
		vx.v = -dir;
		vx.n = norms[0];
		vx.fn_v = norms[1];
		vx.bias = rq_ray_bias(tri, hit_at.z);
		if (dot(vx.n, vx.v) <= 0.0) {
			vx.n = vx.fn_v;
		}
		let edge = rq_edge(tri, pos, hit_at.xy, vx.n, vx.fn_v);
		vx.ng = edge.ng;
		vx.curved = edge.curved;
		vx.raised = dot(edge.lift, edge.lift) > vx.bias * vx.bias;
		let unlit = (materials_aux[tri.meta.y * 6u + 3u].w & 8u) != 0u;
		let inside = CAM_GLASS && back_face && (materials_aux[em].w & 17u) == 16u;
		var uv = cam_uv(tri, hit_at.xy);
		var emitted = bitcast<vec4<f32>>(materials_aux[tri.meta.y * 6u + 1u]).xyz;
		var wanted = CAM_READ_SURFACE;
		if (inside) {
			wanted = CAM_READ_INSIDE;
		} else if (unlit) {
			wanted = CAM_READ_BASE;
		}
		if (emitted.x > 0.0 || emitted.y > 0.0 || emitted.z > 0.0) {
			wanted = wanted | CAM_READ_EMISSIVE;
		}
		let maps = cam_read_maps(em, &uv, wanted);
		emitted = emitted * maps.emissive;
		if (!emitters_found && !unlit && !again) {
			let c = cam_limit(throughput * cam_hit_emission(tri, emitted, dir, hit_at.z, bsdf_pdf), depth > 1u, diffused);
			radiance = radiance + c;
			if (CAM_GUIDES) {
				if (guided) {
					lit_diffuse = lit_diffuse + c * cam_unpack(guide_share);
				} else if (c.x > 0.0 || c.y > 0.0 || c.z > 0.0) {
					cam_guide(CAM_GUIDE_SPECULAR, vec4<f32>(cam_unpack(guide_share) * min(emitted, vec3<f32>(1.0)), 0.0));
				}
			}
		}
		if (CAM_GUIDES && !again) {
			travelled = travelled + hit_at.z;
		}
		if (CAM_GLASS && inside) {
			// Inside a transmissive solid.
			let absorb = bitcast<vec4<f32>>(materials_aux[em + 7u]);
			if (absorb.w > 0.0) {
				let absorbed = pow(absorb.xyz, vec3<f32>(hit_at.z * absorb.w));
				throughput = throughput * absorbed;
				if (CAM_GUIDES) {
					guide_share = cam_pack(cam_unpack(guide_share) * absorbed);
				}
			}
			if (depth >= max_bounces) {
				continue;
			}
			var alpha = cam_ggx_alpha(bitcast<vec4<f32>>(materials_aux[tri.meta.y * 6u + 5u]).x);
			if (CAM_FILTER_GLOSSY) {
				alpha = max(alpha, cam_alpha_floor);
			}
			let r = cam_leave_solid(em, maps, vx.n, vx.fn_v, vx.v, alpha, &rng);
			if (!r.ok) {
				continue;
			}
			if (CAM_FILTER_GLOSSY) {
				cam_filter(cam_leave_solid_pdf(vx.n, vx.v, r.dir, alpha, cam_effective_ior(bitcast<f32>(materials_aux[em].y))));
			}
			throughput = throughput * r.weight;
			orig = cam_leave(pos, vx.fn_v, vx.bias, r.dir);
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
		cam_shade(&vx, tri, hit_at.xy, &uv, maps, unlit, dir);
		if (unlit) {
			if (!diffused) {
				radiance = radiance + cam_limit(throughput * (vx.base + emitted), depth > 1u, false);
			}
			if (CAM_GUIDES && !guided) {
				cam_guide(CAM_GUIDE_ALBEDO, vec4<f32>(0.0, 0.0, 0.0, 1.0));
				cam_guide(CAM_GUIDE_SPECULAR, vec4<f32>(cam_unpack(guide_share) * min(vx.base + emitted, vec3<f32>(1.0)), 0.0));
				cam_guide(CAM_GUIDE_NORMAL, vec4<f32>(vx.n, travelled));
			}
			continue;
		}
		let at_end = depth >= max_bounces;
		// DirectOnly still gathers the sky along one direction, if it escapes.
		let scatters = !at_end || (direct_only && sky_lights);
		let gathered = cam_gather(pos, &vx, CamPath(throughput, guided, guide_share, blurred), select(0u, from_pass, CAM_MORE_RAYS), at_end, scatters, scatters, &rng);
		if (CAM_MORE_RAYS) {
			from_pass = gathered.from_pass;
		}
		let more = CAM_MORE_RAYS && from_pass > 0u;
		let next = gathered.next;
		let was_diffused = diffused;
		var goes_on = !more && scatters && next.ok;
		var smooth_here = false;
		if (CAM_GUIDES && !guided && !more) {
			let k = (1.0 - vx.metallic) * (1.0 - vx.trans);
			smooth_here = !at_end && k < CAM_SMOOTH_DIFFUSE && vx.alpha <= CAM_SMOOTH_ALPHA;
			if (!smooth_here) {
				var n = vx.n;
				if (CAM_NORMAL_MAPS && vx.micro) {
					n = vx.facet.xyz;
				}
				let nv = clamp(dot(n, vx.v), 1e-4, 1.0);
				var coat = 0.0;
				if (CAM_LAYERED) {
					coat = cam_coat(&vx).x * cam_schlick(0.04, nv);
				}
				let ss = cam_ss(&vx);
				let f0 = cam_f0(&vx);
				let rest = (f0 + (vec3<f32>(1.0) - f0) * pow(1.0 - nv, 5.0)) * (1.0 - coat) + vec3<f32>(coat) + vx.base * ((1.0 - vx.metallic) * vx.trans);
				cam_guide(CAM_GUIDE_ALBEDO, vec4<f32>(cam_unpack(guide_share) * (vx.base * (k * (1.0 - ss.w)) + ss.xyz + cam_sheen(&vx).xyz), 1.0));
				cam_guide(CAM_GUIDE_SPECULAR, vec4<f32>(cam_unpack(guide_share) * rest, 0.0));
				cam_guide(CAM_GUIDE_NORMAL, vec4<f32>(n, travelled));
			}
		}
		var own: CamRay; // the path's own ray, which at its end looks for the sky, whose light is then in throughput
		if (goes_on) {
			throughput = throughput * next.weight;
			var facing = vx.fn_v;
			if (vx.curved && cam_over(&vx, next.dir)) {
				// A reflection below the face of a rounded surface is still a reflection.
				facing = vx.ng;
			}
			if (CAM_SPECULAR_CUTS && !(next.pdf == 0.0 && dot(next.dir, facing) < 0.0)) {
				cam_cut_share = next.share;
			}
			if (CAM_GUIDES && !guided) {
				if (smooth_here) {
					guide_share = cam_pack(cam_unpack(guide_share) * select(mix(vec3<f32>(1.0), vx.base, vx.metallic), vx.base, dot(next.dir, facing) < 0.0));
				} else {
					guided = true;
					guide_share = next.share;
				}
			}
			dir = next.dir;
			own.dir = dir;
			own.limit = 1e20;
			own.flags = select(CAM_MASK_SHADOW, cam_ray_mask(next.diffuse, next.dir, facing), CAM_RAY_FLAGS);
			if (at_end) {
				throughput = throughput * eval_sky(dir);
				if (CAM_ENVIRONMENT) {
					throughput = cam_limit(throughput * cam_environment_weight(pos, dir, next.pdf), depth > 0u, diffused);
				} else {
					throughput = cam_limit(throughput, depth > 0u, diffused || next.diffuse);
				}
			} else {
				own.flags = own.flags | CAM_RAY_OPEN;
				diffused = diffused || next.diffuse;
				goes_on = !(throughput.x < 1e-4 && throughput.y < 1e-4 && throughput.z < 1e-4);
				if (CAM_RAY_FLAGS) {
					seen = cam_ray_mask(next.diffuse, dir, facing);
				}
				if (CAM_FILTER_GLOSSY) {
					cam_filter(cam_scatter_pdf(&vx, facing, next));
				}
				bsdf_pdf = next.pdf;
				blurred = blurred || (next.pdf > 0.0 && next.pdf < CAM_SHARP);
				if (CAM_PORTALS) {
					vertex = pos;
				}
			}
			if (cam_rises(&vx, dir)) {
				own.flags = own.flags | CAM_RAY_RISES;
			}
		}

		// From here on the vertex is not needed, only where it is.
		let brought = cam_trace_rays(pos, vx.fn_v, vx.bias, hit_tri, hit_at.xy, gathered.count, goes_on, own);
		if (more) {
			// The next turn shades the same hit again and goes on with the lights after these.
			cam_hold_ray(0u, CamRay(vec3<f32>(0.0, 0.0, 1.0), 0.0, brought.direct, CAM_RAY_OPEN, 0u, cam_pack(cam_share(brought.direct_diffuse, brought.direct))));
			alive = true;
			continue;
		}
		var c = cam_limit(brought.direct, depth > 0u, was_diffused);
		radiance = radiance + c;
		if (CAM_GUIDES) {
			lit_diffuse = lit_diffuse + c * cam_share(brought.direct_diffuse, brought.direct);
		}
		if (CAM_ENVIRONMENT) {
			c = cam_limit(brought.sky, depth > 0u, was_diffused);
			radiance = radiance + c;
			if (CAM_GUIDES) {
				lit_diffuse = lit_diffuse + c * cam_share(brought.sky_diffuse, brought.sky);
			}
		}
		if (at_end) {
			if (brought.last) {
				radiance = radiance + throughput;
				if (CAM_GUIDES) {
					lit_diffuse = lit_diffuse + throughput * cam_unpack(guide_share);
				}
			}
		} else if (brought.goes_on) {
			orig = brought.orig;
			start = brought.start;
			depth = depth + 1u;
			alive = true;
		}
	}

	if (CAM_GUIDES && !CAM_SUMS_IN_FILM) {
		for (var i = 0u; i < CAM_GUIDE_VEC4S; i = i + 1u) {
			output[cam_guides_at + i] = cam_guides[i];
		}
	}
	if (CAM_ADAPTIVE) {
		output[film].w = bitcast<f32>(s | select(0u, 0x80000000u, settled));
	}
}
`
