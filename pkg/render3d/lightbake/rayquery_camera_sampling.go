package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// rqEnvironment says where the camera shader finds what environmentSampler samples the sky by, appended to the sky's texels; see CAM_WORK_ENVIRONMENT. size is that of the grid, 0 for a sky as bright everywhere.
type rqEnvironment struct {
	size, rows, portals, numPortals int
}

// packRQEnvironment adds e's distribution and portals to sky, the texels of packRQSkyCubemap, whose fourth value holds the distribution within their row.
func packRQEnvironment(sky []byte, e *environmentSampler) ([]byte, rqEnvironment) {
	var at rqEnvironment
	if e == nil {
		return sky, at
	}
	put := func(vals ...float32) {
		for _, v := range vals {
			sky = binary.LittleEndian.AppendUint32(sky, math.Float32bits(v))
		}
	}
	if d := e.bright; d != nil {
		at.size = d.size
		if n := 16 * len(d.cols); len(sky) < n {
			// A gradient sky has no texels.
			sky = make([]byte, n)
		}
		for i, c := range d.cols {
			binary.LittleEndian.PutUint32(sky[16*i+12:], math.Float32bits(c))
		}
		at.rows = len(sky) / 16
		before := 0.0
		for _, r := range d.rows {
			put(float32(r), float32(r-before), 0, 0)
			before = r
		}
	}
	at.portals, at.numPortals = len(sky)/16, len(e.portals)
	for i := range e.portals {
		p := &e.portals[i]
		disk := float32(0)
		if p.light.Shape == render3d.AreaShapeDisk {
			disk = 1
		}
		pos := p.light.Position
		put(pos.X, pos.Y, pos.Z, p.area, p.dir.X, p.dir.Y, p.dir.Z, p.light.Width, p.right.X, p.right.Y, p.right.Z, p.light.Height, p.up.X, p.up.Y, p.up.Z, disk)
	}
	return sky, at
}

// rqSobolRandomWGSL draws the choices of the camera shader's paths from the Sobol sequence, as texelRNG does.
const rqSobolRandomWGSL = `
var<private> cam_sobol_pixel: u32;  // the pixel's scramble key
var<private> cam_sobol_sample: u32;
var<private> cam_sobol_vertex: u32; // the camera is 0

fn cam_owen_scramble(value: u32, seed: u32) -> u32 {
	var v = reverseBits(value);
	v = v ^ (v * 0x3d20adeau);
	v = v + seed;
	v = v * ((seed >> 16u) | 1u);
	v = v ^ (v * 0x05526c56u);
	v = v ^ (v * 0x53a22864u);
	return reverseBits(v);
}

// cam_sobol_second is the sequence's second dimension: Pascal's triangle modulo 2, a Kronecker power.
fn cam_sobol_second(index: u32) -> u32 {
	var x = index;
	x = x ^ ((x >> 1u) & 0x55555555u);
	x = x ^ ((x >> 2u) & 0x33333333u);
	x = x ^ ((x >> 4u) & 0x0f0f0f0fu);
	x = x ^ ((x >> 8u) & 0x00ff00ffu);
	x = x ^ (x >> 16u);
	return reverseBits(x);
}

fn cam_sobol_third(index: u32) -> u32 {
	var a = 0x80000000u;
	var b = 0xc0000000u;
	var r = 0u;
	for (var i = index; i != 0u; i = i >> 1u) {
		if ((i & 1u) != 0u) {
			r = r ^ a;
		}
		let c = b ^ a ^ (a >> 2u);
		a = b;
		b = c;
	}
	return r;
}

fn cam_sobol_start(seed: u32, pixel: u32, sample: u32) {
	cam_sobol_pixel = rng_init(seed ^ 0x9216d5d9u, pixel, 0u);
	cam_sobol_sample = sample;
	cam_sobol_vertex = 0u;
}

fn cam_vertex(n: u32) {
	cam_sobol_vertex = n;
}

// cam_draw returns n uniform numbers, at most 3, from a set of the sequence, or random ones for CAM_SET_NONE and after the vertices the sequence covers.
fn cam_draw(set_index: u32, n: u32, state: ptr<function, u32>) -> vec3<f32> {
	if (n == 0u) {
		return vec3<f32>(0.0);
	}
	if (set_index == CAM_SET_NONE || cam_sobol_vertex > CAM_SOBOL_VERTICES) {
		return cam_random(n, state);
	}
	let seed = rng_mix(rng_mix(cam_sobol_pixel ^ set_index) + cam_sobol_vertex);
	let index = cam_owen_scramble(cam_sobol_sample, seed);
	var v = vec3<u32>(cam_owen_scramble(reverseBits(index), rng_mix(seed + 1u)), 0u, 0u);
	if (n > 1u) {
		v.y = cam_owen_scramble(cam_sobol_second(index), rng_mix(seed + 2u));
	}
	if (n == 3u) {
		// Three numbers are a choice and then a point, which takes the sequence's best spread pair of dimensions, the first two.
		v = vec3<u32>(cam_owen_scramble(cam_sobol_third(index), rng_mix(seed + 3u)), v.x, v.y);
	}
	return vec3<f32>(v >> vec3<u32>(8u)) * (1.0 / 16777216.0);
}

// cam_coverage_key is cameraTriData.coverageKey.
fn cam_coverage_key(tri: RQTri, d: vec3<f32>) -> u32 {
	let at = (tri.meta.x >> 4u) + select(0u, 3u, (tri.meta.x & 4u) != 0u) + select(0u, 2u, (tri.meta.x & 8u) != 0u);
	return materials_aux[at].x * 2u + select(0u, 1u, dot(cross(tri.e1_v0.xyz, tri.e2_area.xyz), d) > 0.0);
}

// cam_coverage is Ray.coverage: the number that decides whether the ray hits tri, blended triangle ti, or passes it.
fn cam_coverage(tri: RQTri, ti: u32, o: vec3<f32>, d: vec3<f32>) -> f32 {
	if (cam_sobol_vertex > CAM_SOBOL_VERTICES) {
		return cam_hash(o, d, ti);
	}
	let seed = rng_mix(rng_mix(rng_mix(cam_sobol_pixel ^ CAM_SET_COVERAGE) + cam_sobol_vertex) ^ cam_coverage_key(tri, d));
	let index = cam_owen_scramble(cam_sobol_sample, seed);
	return f32(cam_owen_scramble(reverseBits(index), rng_mix(seed + 1u)) >> 8u) * (1.0 / 16777216.0);
}
`

// rqIndependentRandomWGSL are the camera shader's calls to the Sobol sampler without one.
const rqIndependentRandomWGSL = `
fn cam_sobol_start(seed: u32, pixel: u32, sample: u32) {
}

fn cam_vertex(n: u32) {
}

fn cam_draw(set_index: u32, n: u32, state: ptr<function, u32>) -> vec3<f32> {
	return cam_random(n, state);
}

fn cam_coverage(tri: RQTri, ti: u32, o: vec3<f32>, d: vec3<f32>) -> f32 {
	return cam_hash(o, d, ti);
}
`

// rqCameraRandomWGSL draws the camera shader's random numbers.
const rqCameraRandomWGSL = `
// cam_random returns n independent uniform numbers, at most 3.
fn cam_random(n: u32, state: ptr<function, u32>) -> vec3<f32> {
	var u = vec3<f32>(0.0);
	if (n > 0u) {
		u.x = rng_f32(state);
	}
	if (n > 1u) {
		u.y = rng_f32(state);
	}
	if (n > 2u) {
		u.z = rng_f32(state);
	}
	return u;
}
`

// rqCameraEnvironmentWGSL is environment_sampling.go.
const rqCameraEnvironmentWGSL = `
// cam_sky_bright is skyDistribution.sample.
fn cam_sky_bright(u1: f32, u2: f32) -> vec3<f32> {
	let e = bitcast<vec4<u32>>(work[CAM_WORK_ENVIRONMENT]);
	var lo = 0u;
	var hi = 6u * e.x - 1u;
	while (lo < hi) {
		let mid = (lo + hi) >> 1u;
		if (sky_cube[e.y + mid].x > u1) {
			hi = mid;
		} else {
			lo = mid + 1u;
		}
	}
	let row = lo;
	let r = sky_cube[e.y + row];
	let ty = clamp(1.0 - (r.x - u1) / max(r.y, 1e-20), 0.0, 1.0);
	let first = row * e.x;
	lo = 0u;
	hi = e.x - 1u;
	while (lo < hi) {
		let mid = (lo + hi) >> 1u;
		if (sky_cube[first + mid].w > u2) {
			hi = mid;
		} else {
			lo = mid + 1u;
		}
	}
	var left = 0.0;
	if (lo > 0u) {
		left = sky_cube[first + lo - 1u].w;
	}
	let tx = clamp((u2 - left) / max(sky_cube[first + lo].w - left, 1e-20), 0.0, 1.0);
	let sc = 2.0 * (f32(lo) + tx) / f32(e.x) - 1.0;
	let tc = 2.0 * (f32(row % e.x) + ty) / f32(e.x) - 1.0;
	var d = vec3<f32>(-sc, -tc, -1.0);
	switch (row / e.x) {
		case 0u: { d = vec3<f32>(1.0, -tc, -sc); }
		case 1u: { d = vec3<f32>(-1.0, -tc, sc); }
		case 2u: { d = vec3<f32>(sc, 1.0, tc); }
		case 3u: { d = vec3<f32>(sc, -1.0, -tc); }
		case 4u: { d = vec3<f32>(sc, -tc, 1.0); }
		default: {}
	}
	return normalize(d);
}

// cam_sky_bright_pdf is skyDistribution.pdf.
fn cam_sky_bright_pdf(dir: vec3<f32>) -> f32 {
	let e = bitcast<vec4<u32>>(work[CAM_WORK_ENVIRONMENT]);
	let at = sky_cube_at(dir);
	if (e.x == 0u || at.w <= 0.0) {
		return 0.0;
	}
	let size = f32(e.x);
	let x = min(u32(at.y * size), e.x - 1u);
	let row = u32(at.x) * e.x + min(u32(at.z * size), e.x - 1u);
	var c = sky_cube[row * e.x + x].w;
	if (x > 0u) {
		c = c - sky_cube[row * e.x + x - 1u].w;
	}
	let a = 2.0 * at.y - 1.0;
	let b = 2.0 * at.z - 1.0;
	let d2 = 1.0 + a * a + b * b;
	return sky_cube[e.y + row].y * c * (size * size / 4.0) * (d2 * sqrt(d2));
}

// cam_faces_portal is environmentPortal.faces for the portal at p.
fn cam_faces_portal(p: u32, pos: vec3<f32>) -> bool {
	let dir = sky_cube[p + 1u];
	return dot(pos - sky_cube[p].xyz, dir.xyz) > min(max(dir.w, sky_cube[p + 2u].w), 1.0) * 1e-3;
}

// cam_portal_pdf is environmentPortal.pdf.
fn cam_portal_pdf(p: u32, pos: vec3<f32>, dir: vec3<f32>) -> f32 {
	let at = sky_cube[p];
	let axis = sky_cube[p + 1u];
	let right = sky_cube[p + 2u];
	let up = sky_cube[p + 3u];
	let c = -dot(dir, axis.xyz);
	if (!(c > 1e-6)) {
		return 0.0;
	}
	let rel = pos - at.xyz;
	let t = dot(rel, axis.xyz) / c;
	let hit = rel + dir * t;
	let q = vec2<f32>(dot(hit, right.xyz), dot(hit, up.xyz)) / (0.5 * vec2<f32>(axis.w, right.w));
	var inside = abs(q.x) <= 1.0 && abs(q.y) <= 1.0;
	if (up.w > 0.5) {
		inside = dot(q, q) <= 1.0;
	}
	if (!(t > 0.0) || !inside) {
		return 0.0;
	}
	return t * t / (at.w * c);
}

// cam_environment_pdf is environmentSampler.pdf.
fn cam_environment_pdf(pos: vec3<f32>, dir: vec3<f32>) -> f32 {
	if (CAM_PORTALS) {
		let e = bitcast<vec4<u32>>(work[CAM_WORK_ENVIRONMENT]);
		var through = 0.0;
		var facing = 0.0;
		for (var i = 0u; i < e.w; i = i + 1u) {
			let p = e.z + 4u * i;
			if (cam_faces_portal(p, pos)) {
				facing = facing + 1.0;
				through = through + cam_portal_pdf(p, pos, dir);
			}
		}
		if (facing > 0.0) {
			if (through <= 0.0) {
				return 0.0;
			}
			if (e.x == 0u) {
				return through / facing;
			}
			return 0.5 * (through / facing) + 0.5 * cam_sky_bright_pdf(dir);
		}
	}
	return cam_sky_bright_pdf(dir);
}

// cam_environment_sample is environmentSampler.sample: a direction and its density, 0 where it found none.
fn cam_environment_sample(pos: vec3<f32>, u: vec3<f32>) -> vec4<f32> {
	let e = bitcast<vec4<u32>>(work[CAM_WORK_ENVIRONMENT]);
	var choice = u.x;
	var dir = vec3<f32>(0.0);
	var found = false;
	if (CAM_PORTALS) {
		var facing = 0u;
		for (var i = 0u; i < e.w; i = i + 1u) {
			if (cam_faces_portal(e.z + 4u * i, pos)) {
				facing = facing + 1u;
			}
		}
		if (facing > 0u && (e.x == 0u || choice < 0.5)) {
			if (e.x != 0u) {
				choice = choice * 2.0;
			}
			var pick = min(u32(choice * f32(facing)), facing - 1u);
			for (var i = 0u; i < e.w; i = i + 1u) {
				let p = e.z + 4u * i;
				if (!cam_faces_portal(p, pos)) {
					continue;
				}
				if (pick == 0u) {
					let right = sky_cube[p + 2u];
					let up = sky_cube[p + 3u];
					let at = area_point(2.0 * u.y - 1.0, 2.0 * u.z - 1.0, 0.5 * vec2<f32>(sky_cube[p + 1u].w, right.w), up.w > 0.5);
					dir = normalize(sky_cube[p].xyz + right.xyz * at.x + up.xyz * at.y - pos);
					found = true;
					break;
				}
				pick = pick - 1u;
			}
		}
	}
	if (!found) {
		if (e.x == 0u) {
			return vec4<f32>(0.0);
		}
		dir = cam_sky_bright(u.y, u.z);
	}
	return vec4<f32>(dir, cam_environment_pdf(pos, dir));
}

// cam_environment_weight is environmentSampler.weight.
fn cam_environment_weight(pos: vec3<f32>, dir: vec3<f32>, bsdf_pdf: f32) -> f32 {
	if (!(bsdf_pdf > 0.0)) {
		return 1.0;
	}
	return cam_power_heuristic(bsdf_pdf, cam_environment_pdf(pos, dir));
}

// cam_diffuse_rays is the part of f, the light s reflects from l, whose lobes send diffuse rays, where pdf is the density of all of them, as cam_pdf returned it last; see seenLobes.
fn cam_diffuse_rays(s: ptr<function, CamVertex>, l: vec3<f32>, f: vec3<f32>, pdf: f32) -> vec3<f32> {
	if (CAM_NORMAL_MAPS && (*s).micro) {
		return (*s).shown_diffuse;
	}
	if (!(pdf > 0.0)) {
		return f;
	}
	return f * min((*s).diffuse_pdf / pdf, 1.0);
}
`

// rqCameraPathsWGSL is what lightPaths sets: the clamps, and FilterGlossy, which keeps the smallest density a path's directions were sampled with.
const rqCameraPathsWGSL = `
var<private> cam_min_pdf: f32;
var<private> cam_alpha_floor: f32;

// cam_limit is lightPaths.clamp: interreflected is set for light that scatters more than once on its way to the camera.
fn cam_limit(c: vec3<f32>, interreflected: bool, diffused: bool) -> vec3<f32> {
	if (CAM_CLAMPS) {
		let limit = select(work[CAM_WORK_PATHS].x, work[CAM_WORK_PATHS].y, interreflected);
		if (limit > 0.0) {
			let l = luminance3(c);
			if (!(l > limit)) {
				return c;
			}
			if (!cam_finite(l)) {
				return clamp_rad(c, limit);
			}
			return c * (limit / l);
		}
	}
	if (diffused) {
		return clamp_rad(c, RQ_MAX_INDIRECT_CLAMP);
	}
	return c;
}

fn cam_filter_start() {
	cam_min_pdf = 1e30;
	cam_alpha_floor = 0.0;
}

// cam_filter widens the glossy lobes after a direction sampled with density pdf, as pathState.advance does.
fn cam_filter(pdf: f32) {
	cam_min_pdf = min(cam_min_pdf, pdf);
	let blur = cam_min_pdf / work[CAM_WORK_PATHS].z;
	if (blur < 1.0) {
		cam_alpha_floor = 0.5 * sqrt(1.0 - blur);
	}
}

// cam_refraction_pdf is refractionPdf, times the share of what does not reflect when that is asked for.
fn cam_refraction_pdf(n_in: vec3<f32>, v: vec3<f32>, l: vec3<f32>, alpha: f32, eta: f32, dielectric: bool) -> f32 {
	var h = v + l * eta;
	let hl = length(h);
	if (!(hl > 1e-5)) {
		return 1e30;
	}
	h = h / hl;
	if (dot(h, n_in) < 0.0) {
		h = -h;
	}
	let vh = dot(v, h);
	let lh = dot(l, h);
	let nv = dot(n_in, v);
	if (!(vh > 0.0) || !(nv > 0.0) || !(lh < 0.0)) {
		return 1e30;
	}
	let ndoth = max(dot(n_in, h), 0.0);
	// The density of reflecting is that of the visible normals over 4 v.h.
	let visible = 4.0 * vh * cam_ggx_reflect_pdf(ndoth, nv, alpha);
	var share = 1.0;
	if (dielectric) {
		share = 1.0 - cam_fresnel_dielectric(vh, eta);
	}
	return share * visible * eta * eta * -lh / (hl * hl);
}

// cam_scatter_pdf is scatterPdf.
fn cam_scatter_pdf(s: ptr<function, CamVertex>, facing: vec3<f32>, next: CamScatter) -> f32 {
	if (next.pdf > 0.0) {
		return next.pdf;
	}
	if (dot(next.dir, facing) < 0.0) {
		var n = (*s).n;
		if (CAM_NORMAL_MAPS && (*s).micro) {
			n = (*s).facet.xyz;
		}
		return cam_probs(s, dot(n, (*s).v)).trans * cam_refraction_pdf(n, (*s).v, next.dir, (*s).alpha, cam_effective_ior(bitcast<f32>(materials_aux[(*s).material].y)), false);
	}
	return next.spread;
}

// cam_leave_solid_pdf is the density pathState.leaveSolid counts.
fn cam_leave_solid_pdf(n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, alpha: f32, ior: f32) -> f32 {
	if (dot(n, l) > 0.0) {
		let h = safe_norm(v + l, n);
		return cam_fresnel_dielectric(dot(v, h), 1.0 / ior) * cam_ggx_reflect_pdf(max(dot(n, h), 0.0), dot(n, v), alpha);
	}
	return cam_refraction_pdf(n, v, l, alpha, 1.0 / ior, true);
}
`
