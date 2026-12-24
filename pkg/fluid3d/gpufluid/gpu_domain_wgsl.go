package gpufluid

// WGSL compute shaders for GPUDomain (3D Eulerian smoke/fire solver).
// Each compute pass is compiled with only the bind group declarations required
// by its stage (sim or pack) so every pipeline binds at most 8 storage buffers
// (matching WebGPU, D3D11 cs_5_0, and OpenGL 4.3 limits).
//
// Velocity lives on fluid3d.Domain's staggered MAC faces: one f32 buffer holds the X faces ((NX+1)*NY*NZ), then the Y faces (NX*(NY+1)*NZ), then the Z faces (NX*NY*(NZ+1)), each indexed as the CPU indexes its own face grid. Every kernel copies the CPU's arithmetic, including its operation order and the constants it rounds to float32 on the host, so both paths solve the same discrete equations.

const gpuDomainTypesWGSL = `struct FluidParams {
	dims: vec4<u32>,            // x = nx, y = ny, z = nz, w = boundary (0=closed, 1=open)
	size_dt: vec4<f32>,         // xyz = domain size, w = subDt
	inv_h: vec4<f32>,           // xyz = 1 / (size / n) per axis, w = vorticity
	forces: vec4<f32>,          // x = buoyancy, y = heatBuoyancy, z = dissipation, w = cooling
	fire: vec4<f32>,            // x = reactionSpeed, y = flameSmoke, z = flameHeat, w = ignition
	light: vec4<f32>,           // xyz = unit localToLight, w = extinction
	pack: vec4<u32>,            // x = rowU32, y = nSources, z = fireEnabled, w = 0
	vort: vec4<f32>,            // x = confinement coefficient (Vorticity * 10 * cellH * subDt), y = source jitter amplitude (Vorticity * 3 * subDt)
	faces: vec4<u32>,           // x = first Y face, y = first Z face, z = face count
	dt_inv_h: vec4<f32>,        // xyz = subDt * inv_h per axis, w = SOR factor
	rates: vec4<f32>,           // x = source heat blend, y = source velocity blend, z = buoyancy * 0.5 * subDt, w = heatBuoyancy * 0.5 * subDt
	decay: vec4<f32>,           // x = 1 / (1 + dissipation * subDt), y = 1 / (1 + cooling * subDt), z = reactionSpeed * subDt, w = its reciprocal
	poisson: vec4<f32>,         // xyz = inv_h squared per axis, w = 0
	inv_n: vec4<f32>,           // xyz = 1 / n per axis, w = 0
}

struct GPUSource {
	m0: vec4<f32>,              // DomainToSource column 0
	m1: vec4<f32>,              // DomainToSource column 1
	m2: vec4<f32>,              // DomainToSource column 2
	m3: vec4<f32>,              // DomainToSource column 3
	vel_rate: vec4<f32>,        // xyz = velocity, w = rate (EmitAdd) or density (EmitReplace)
	temp_fuel: vec4<f32>,       // x = temperature, y = fuel, z = shape (0=sphere, 1=box, 2=mask), w = mode (0=add, 1=replace)
	extra: vec4<u32>,           // xy = source index * jitterSrcMul (u64 lo, hi), z = first mask weight in masks (SourceMask only), w = 1 without jitter
}

struct SourceBlock {
	items: array<GPUSource, 16>,
}

fn cell_idx(x: u32, y: u32, z: u32) -> u32 {
	return x + params.dims.x * (y + params.dims.y * z);
}
`

// Simulation stage bindings: 3 uniform buffers + 7 storage buffers (<= 8).
const gpuDomainSimBindingsWGSL = gpuDomainTypesWGSL + `
@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<uniform> sources: SourceBlock;
@group(0) @binding(2) var<storage, read_write> vel_a: array<f32>;
@group(0) @binding(3) var<storage, read_write> vel_b: array<f32>;
@group(0) @binding(4) var<storage, read_write> scalar_in: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read_write> scalar_out: array<vec4<f32>>;
@group(0) @binding(6) var<storage, read_write> div_buf: array<f32>;
@group(0) @binding(7) var<storage, read_write> press: array<f32>;
@group(0) @binding(8) var<storage, read> masks: array<f32>;

struct SubstepParams {
	seed: vec4<u32>,            // xy = Seed ^ subIndex * jitterSubMul (u64 lo, hi)
}

@group(0) @binding(9) var<uniform> substep: SubstepParams;

fn u_idx(i: u32, j: u32, k: u32) -> u32 {
	return i + (params.dims.x + 1u) * (j + params.dims.y * k);
}

fn v_idx(i: u32, j: u32, k: u32) -> u32 {
	return params.faces.x + i + params.dims.x * (j + (params.dims.y + 1u) * k);
}

fn w_idx(i: u32, j: u32, k: u32) -> u32 {
	return params.faces.y + i + params.dims.x * (j + params.dims.y * k);
}

// clamp_cpu is fluid3d's clamp32: NaN clamps to lo.
fn clamp_cpu(v: f32, lo: f32, hi: f32) -> f32 {
	if (!(v >= lo)) {
		return lo;
	}
	if (v > hi) {
		return hi;
	}
	return v;
}

fn lerp_cpu(a: f32, b: f32, t: f32) -> f32 {
	return a + t * (b - a);
}

// sample_vel_a is fluid3d's sampleGrid3D over the face grid of size (gx, gy, gz) starting at base in vel_a; open boundaries read zero more than half a sample outside it.
fn sample_vel_a(base: u32, gx: u32, gy: u32, gz: u32, sx: f32, sy: f32, sz: f32) -> f32 {
	let max_x = f32(gx - 1u);
	let max_y = f32(gy - 1u);
	let max_z = f32(gz - 1u);
	if (params.dims.w != 0u) {
		if (!(sx >= -0.5 && sx <= max_x + 0.5 && sy >= -0.5 && sy <= max_y + 0.5 && sz >= -0.5 && sz <= max_z + 0.5)) {
			return 0.0;
		}
	}
	let x = clamp_cpu(sx, 0.0, max_x);
	let y = clamp_cpu(sy, 0.0, max_y);
	let z = clamp_cpu(sz, 0.0, max_z);
	let i0 = u32(x);
	let j0 = u32(y);
	let k0 = u32(z);
	let i1 = min(i0 + 1u, gx - 1u);
	let j1 = min(j0 + 1u, gy - 1u);
	let k1 = min(k0 + 1u, gz - 1u);
	let tx = x - f32(i0);
	let ty = y - f32(j0);
	let tz = z - f32(k0);
	let plane = gx * gy;
	let z0 = base + k0 * plane;
	let z1 = base + k1 * plane;
	let y0 = j0 * gx;
	let y1 = j1 * gx;
	let c00 = lerp_cpu(vel_a[z0 + y0 + i0], vel_a[z0 + y0 + i1], tx);
	let c10 = lerp_cpu(vel_a[z0 + y1 + i0], vel_a[z0 + y1 + i1], tx);
	let c01 = lerp_cpu(vel_a[z1 + y0 + i0], vel_a[z1 + y0 + i1], tx);
	let c11 = lerp_cpu(vel_a[z1 + y1 + i0], vel_a[z1 + y1 + i1], tx);
	return lerp_cpu(lerp_cpu(c00, c10, ty), lerp_cpu(c01, c11, ty), tz);
}

fn sample_scalar_in(sx: f32, sy: f32, sz: f32) -> vec4<f32> {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let x = clamp_cpu(sx, 0.0, f32(nx - 1u));
	let y = clamp_cpu(sy, 0.0, f32(ny - 1u));
	let z = clamp_cpu(sz, 0.0, f32(nz - 1u));
	let i0 = u32(x);
	let j0 = u32(y);
	let k0 = u32(z);
	let i1 = min(i0 + 1u, nx - 1u);
	let j1 = min(j0 + 1u, ny - 1u);
	let k1 = min(k0 + 1u, nz - 1u);
	let tx = x - f32(i0);
	let ty = y - f32(j0);
	let tz = z - f32(k0);

	let c000 = scalar_in[cell_idx(i0, j0, k0)];
	let c100 = scalar_in[cell_idx(i1, j0, k0)];
	let c010 = scalar_in[cell_idx(i0, j1, k0)];
	let c110 = scalar_in[cell_idx(i1, j1, k0)];
	let c001 = scalar_in[cell_idx(i0, j0, k1)];
	let c101 = scalar_in[cell_idx(i1, j0, k1)];
	let c011 = scalar_in[cell_idx(i0, j1, k1)];
	let c111 = scalar_in[cell_idx(i1, j1, k1)];

	let c00 = c000 + tx * (c100 - c000);
	let c10 = c010 + tx * (c110 - c010);
	let c01 = c001 + tx * (c101 - c001);
	let c11 = c011 + tx * (c111 - c011);
	let c0 = c00 + ty * (c10 - c00);
	let c1 = c01 + ty * (c11 - c01);
	return c0 + tz * (c1 - c0);
}

fn source_falloff(shape: f32, q: vec3<f32>) -> f32 {
	if (shape > 0.5) {
		let a = abs(q);
		if (a.x >= 0.5 || a.y >= 0.5 || a.z >= 0.5) {
			return 0.0;
		}
		let m = max(a.x, max(a.y, a.z));
		let dist = 0.5 - m;
		if (dist >= 0.1) {
			return 1.0;
		}
		let t = clamp_cpu(dist * 10.0, 0.0, 1.0);
		return (t * t) * (3.0 - 2.0 * t);
	}
	let s = q * 2.0;
	let r2 = (s.x * s.x + s.y * s.y) + s.z * s.z;
	if (r2 >= 1.0) {
		return 0.0;
	}
	if (r2 <= 0.36) {
		return 1.0;
	}
	let t = clamp_cpu((1.0 - r2) * 1.5625, 0.0, 1.0);
	return (t * t) * (3.0 - 2.0 * t);
}

// source_weight is source s's falloff at cell (x, y, z), fluid3d.Domain's mask weight or shape falloff at the cell center.
fn source_weight(s: u32, x: u32, y: u32, z: u32) -> f32 {
	let src = sources.items[s];
	if (src.temp_fuel.z > 1.5) {
		return masks[src.extra.z + cell_idx(x, y, z)];
	}
	let p = vec3<f32>(
		(f32(x) + 0.5) * params.inv_n.x - 0.5,
		(f32(y) + 0.5) * params.inv_n.y - 0.5,
		(f32(z) + 0.5) * params.inv_n.z - 0.5,
	);
	let q = src.m0.xyz * p.x + src.m1.xyz * p.y + src.m2.xyz * p.z + src.m3.xyz;
	return source_falloff(src.temp_fuel.z, q);
}

// u64 arithmetic on vec2<u32>(lo, hi) for fluid3d.Domain's splitmix64 jitter hash.
fn mul32_wide(a: u32, b: u32) -> vec2<u32> {
	let a0 = a & 0xffffu;
	let a1 = a >> 16u;
	let b0 = b & 0xffffu;
	let b1 = b >> 16u;
	let p00 = a0 * b0;
	let p01 = a0 * b1;
	let p10 = a1 * b0;
	let p11 = a1 * b1;
	let mid = (p00 >> 16u) + (p01 & 0xffffu) + (p10 & 0xffffu);
	return vec2<u32>((p00 & 0xffffu) | (mid << 16u), p11 + (p01 >> 16u) + (p10 >> 16u) + (mid >> 16u));
}

fn u64_mul(a: vec2<u32>, b: vec2<u32>) -> vec2<u32> {
	let p = mul32_wide(a.x, b.x);
	return vec2<u32>(p.x, p.y + a.x * b.y + a.y * b.x);
}

fn u64_add(a: vec2<u32>, b: vec2<u32>) -> vec2<u32> {
	let lo = a.x + b.x;
	return vec2<u32>(lo, a.y + b.y + select(0u, 1u, lo < a.x));
}

fn u64_xor_shr(a: vec2<u32>, s: u32) -> vec2<u32> {
	return vec2<u32>(a.x ^ ((a.x >> s) | (a.y << (32u - s))), a.y ^ (a.y >> s));
}

fn splitmix64(x0: vec2<u32>) -> vec2<u32> {
	var x = u64_add(x0, vec2<u32>(0x7f4a7c15u, 0x9e3779b9u));
	x = u64_mul(u64_xor_shr(x, 30u), vec2<u32>(0x1ce4e5b9u, 0xbf58476du));
	x = u64_mul(u64_xor_shr(x, 27u), vec2<u32>(0x133111ebu, 0x94d049bbu));
	return u64_xor_shr(x, 31u);
}

fn jitter_base(s: u32, x: u32, y: u32, z: u32) -> vec2<u32> {
	var b = substep.seed.xy ^ sources.items[s].extra.xy;
	b = b ^ u64_mul(vec2<u32>(x, 0u), vec2<u32>(0x133111ebu, 0x94d049bbu));
	b = b ^ u64_mul(vec2<u32>(y, 0u), vec2<u32>(0x6659fd93u, 0xd6e8feb8u));
	b = b ^ u64_mul(vec2<u32>(z, 0u), vec2<u32>(0x27f8862du, 0xa5a3564eu));
	return b;
}

// jitter_unit maps the top 24 bits of splitmix64(base + n) to [-1, 1].
fn jitter_unit(base: vec2<u32>, n: u32) -> f32 {
	let h = splitmix64(u64_add(base, vec2<u32>(n, 0u)));
	return f32(h.y >> 8u) / 16777216.0 * 2.0 - 1.0;
}

// source_face_half is the velocity source s adds along axis to each of the two faces of cell (x, y, z) normal to that axis: half of the blended source velocity plus the seeded jitter, as fluid3d.Domain's injectSources computes it.
fn source_face_half(s: u32, axis: u32, x: u32, y: u32, z: u32) -> f32 {
	let w = source_weight(s, x, y, z);
	if (!(w > 0.0)) {
		return 0.0;
	}
	let src = sources.items[s];
	var jit = 0.0;
	if (params.vort.y > 0.0 && src.extra.w == 0u) {
		let scale = params.vort.y * w;
		let u = jitter_unit(jitter_base(s, x, y, z), axis + 1u);
		if (axis == 1u) {
			jit = (u * 0.25) * scale;
		} else {
			jit = u * scale;
		}
	}
	var vel = src.vel_rate.x;
	if (axis == 1u) {
		vel = src.vel_rate.y;
	} else if (axis == 2u) {
		vel = src.vel_rate.z;
	}
	if (vel == 0.0 && jit == 0.0) {
		return 0.0;
	}
	let va = params.rates.y * w;
	return (va * vel + jit) * 0.5;
}
`

// Volume packing stage bindings: 1 uniform buffer + 2 storage buffers (1 ro, 1 rw).
const gpuDomainPackBindingsWGSL = gpuDomainTypesWGSL + `
@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<storage, read> scalar_in: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read_write> pack_out: array<u32>;

fn sample_scalar_in(fx: f32, fy: f32, fz: f32) -> vec4<f32> {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let cx = clamp(fx, 0.0, f32(nx - 1u));
	let cy = clamp(fy, 0.0, f32(ny - 1u));
	let cz = clamp(fz, 0.0, f32(nz - 1u));
	let x0 = u32(floor(cx));
	let y0 = u32(floor(cy));
	let z0 = u32(floor(cz));
	let x1 = min(x0 + 1u, nx - 1u);
	let y1 = min(y0 + 1u, ny - 1u);
	let z1 = min(z0 + 1u, nz - 1u);
	let tx = cx - f32(x0);
	let ty = cy - f32(y0);
	let tz = cz - f32(z0);

	let c000 = scalar_in[cell_idx(x0, y0, z0)];
	let c100 = scalar_in[cell_idx(x1, y0, z0)];
	let c010 = scalar_in[cell_idx(x0, y1, z0)];
	let c110 = scalar_in[cell_idx(x1, y1, z0)];
	let c001 = scalar_in[cell_idx(x0, y0, z1)];
	let c101 = scalar_in[cell_idx(x1, y0, z1)];
	let c011 = scalar_in[cell_idx(x0, y1, z1)];
	let c111 = scalar_in[cell_idx(x1, y1, z1)];

	let c00 = mix(c000, c100, tx);
	let c10 = mix(c010, c110, tx);
	let c01 = mix(c001, c101, tx);
	let c11 = mix(c011, c111, tx);
	return mix(mix(c00, c10, ty), mix(c01, c11, ty), tz);
}

fn f32_to_f16(v: f32) -> u32 {
	let bits = bitcast<u32>(v);
	let sign = (bits >> 16u) & 0x8000u;
	let exp = i32((bits >> 23u) & 0xffu) - 127;
	let mant = bits & 0x7fffffu;
	if (exp == 128) {
		if (mant != 0u) {
			return 0u;
		}
		return sign | 0x7bffu;
	}
	if (exp > 15) {
		return sign | 0x7bffu;
	}
	if (exp < -14) {
		if (exp < -24) {
			return sign;
		}
		let shift = u32(-14 - exp);
		let m = (mant | 0x800000u) >> (shift + 13u);
		return sign | m;
	}
	let h_exp = u32(exp + 15) << 10u;
	let h_mant = mant >> 13u;
	return sign | h_exp | h_mant;
}
`

// Cell kernels dispatch over (NX, NY, NZ); face kernels dispatch over (NX+1, NY+1, NZ+1) and each invocation handles the X, Y and Z faces at its index that exist.
const gpuDomainClearWGSL = `@compute @workgroup_size(4, 4, 4)
fn clear_domain(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x > nx || gid.y > ny || gid.z > nz) {
		return;
	}
	if (gid.y < ny && gid.z < nz) {
		let f = u_idx(gid.x, gid.y, gid.z);
		vel_a[f] = 0.0;
		vel_b[f] = 0.0;
	}
	if (gid.x < nx && gid.z < nz) {
		let f = v_idx(gid.x, gid.y, gid.z);
		vel_a[f] = 0.0;
		vel_b[f] = 0.0;
	}
	if (gid.x < nx && gid.y < ny) {
		let f = w_idx(gid.x, gid.y, gid.z);
		vel_a[f] = 0.0;
		vel_b[f] = 0.0;
	}
	if (gid.x < nx && gid.y < ny && gid.z < nz) {
		let idx = cell_idx(gid.x, gid.y, gid.z);
		scalar_in[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		scalar_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		div_buf[idx] = 0.0;
		press[idx] = 0.0;
	}
}
`

// advect_vel is fluid3d.Domain's execAdvectVelX/Y/Z: each face traces back by the velocity averaged onto it from the four nearest faces of each other axis and samples its own face grid in vel_a, writing vel_b.
const gpuDomainAdvectVelWGSL = `@compute @workgroup_size(4, 4, 4)
fn advect_vel(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i > nx || j > ny || k > nz) {
		return;
	}
	let dtx = params.dt_inv_h.x;
	let dty = params.dt_inv_h.y;
	let dtz = params.dt_inv_h.z;
	if (j < ny && k < nz) {
		let il = max(i, 1u) - 1u;
		let ir = min(i, nx - 1u);
		let f = u_idx(i, j, k);
		let vx = vel_a[f];
		let vy = ((vel_a[v_idx(il, j, k)] + vel_a[v_idx(ir, j, k)]) + (vel_a[v_idx(il, j + 1u, k)] + vel_a[v_idx(ir, j + 1u, k)])) * 0.25;
		let vz = ((vel_a[w_idx(il, j, k)] + vel_a[w_idx(ir, j, k)]) + (vel_a[w_idx(il, j, k + 1u)] + vel_a[w_idx(ir, j, k + 1u)])) * 0.25;
		if (i > 0u && i < nx && vx == 0.0 && vy == 0.0 && vz == 0.0) {
			vel_b[f] = 0.0;
		} else {
			vel_b[f] = sample_vel_a(0u, nx + 1u, ny, nz, f32(i) - vx * dtx, f32(j) - vy * dty, f32(k) - vz * dtz);
		}
	}
	if (i < nx && k < nz) {
		let jl = max(j, 1u) - 1u;
		let jr = min(j, ny - 1u);
		let f = v_idx(i, j, k);
		let vy = vel_a[f];
		let vx = ((vel_a[u_idx(i, jl, k)] + vel_a[u_idx(i + 1u, jl, k)]) + (vel_a[u_idx(i, jr, k)] + vel_a[u_idx(i + 1u, jr, k)])) * 0.25;
		let vz = ((vel_a[w_idx(i, jl, k)] + vel_a[w_idx(i, jr, k)]) + (vel_a[w_idx(i, jl, k + 1u)] + vel_a[w_idx(i, jr, k + 1u)])) * 0.25;
		vel_b[f] = sample_vel_a(params.faces.x, nx, ny + 1u, nz, f32(i) - vx * dtx, f32(j) - vy * dty, f32(k) - vz * dtz);
	}
	if (i < nx && j < ny) {
		let kl = max(k, 1u) - 1u;
		let kr = min(k, nz - 1u);
		let f = w_idx(i, j, k);
		let vz = vel_a[f];
		let vx = ((vel_a[u_idx(i, j, kl)] + vel_a[u_idx(i + 1u, j, kl)]) + (vel_a[u_idx(i, j, kr)] + vel_a[u_idx(i + 1u, j, kr)])) * 0.25;
		let vy = ((vel_a[v_idx(i, j, kl)] + vel_a[v_idx(i, j + 1u, kl)]) + (vel_a[v_idx(i, j, kr)] + vel_a[v_idx(i, j + 1u, kr)])) * 0.25;
		vel_b[f] = sample_vel_a(params.faces.y, nx, ny, nz + 1u, f32(i) - vx * dtx, f32(j) - vy * dty, f32(k) - vz * dtz);
	}
}
`

// inject_scalars adds every source's density, fuel and temperature to its cells in source order, as fluid3d.Domain's injectSources does.
const gpuDomainInjectScalarsWGSL = `@compute @workgroup_size(4, 4, 4)
fn inject_scalars(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let dt = params.size_dt.w;
	var sc = scalar_in[idx];
	for (var s = 0u; s < params.pack.y; s = s + 1u) {
		let src = sources.items[s];
		let falloff = source_weight(s, gid.x, gid.y, gid.z);
		if (!(falloff > 0.0)) {
			continue;
		}
		if (src.temp_fuel.w > 0.5) {
			let target_d = src.vel_rate.w * falloff;
			if (target_d > sc.x) {
				sc.x = target_d;
			}
		} else if (src.vel_rate.w > 0.0) {
			sc.x = sc.x + (src.vel_rate.w * dt) * falloff;
		}
		if (params.pack.z != 0u && src.temp_fuel.y > 0.0) {
			sc.z = sc.z + (src.temp_fuel.y * dt) * falloff;
		}
		if (src.temp_fuel.x > 0.0) {
			let target_t = src.temp_fuel.x * falloff;
			if (target_t > sc.y) {
				if (src.temp_fuel.w > 0.5) {
					sc.y = target_t;
				} else {
					sc.y = sc.y + params.rates.x * (target_t - sc.y);
				}
			}
		}
	}
	scalar_in[idx] = sc;
}
`

// inject_vel_buoyancy adds every source's velocity and jitter to the faces of its cells, the lower cell first, source by source, then the buoyancy of the two cells each interior Y face separates, as fluid3d.Domain's injectSources and execBuoyancy do.
const gpuDomainInjectVelWGSL = `@compute @workgroup_size(4, 4, 4)
fn inject_vel_buoyancy(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i > nx || j > ny || k > nz) {
		return;
	}
	let n_src = params.pack.y;
	if (j < ny && k < nz) {
		let f = u_idx(i, j, k);
		var u = vel_b[f];
		for (var s = 0u; s < n_src; s = s + 1u) {
			if (i > 0u) { u = u + source_face_half(s, 0u, i - 1u, j, k); }
			if (i < nx) { u = u + source_face_half(s, 0u, i, j, k); }
		}
		vel_b[f] = u;
	}
	if (i < nx && k < nz) {
		let f = v_idx(i, j, k);
		var v = vel_b[f];
		for (var s = 0u; s < n_src; s = s + 1u) {
			if (j > 0u) { v = v + source_face_half(s, 1u, i, j - 1u, k); }
			if (j < ny) { v = v + source_face_half(s, 1u, i, j, k); }
		}
		if (j > 0u && j < ny) {
			let c0 = scalar_in[cell_idx(i, j - 1u, k)];
			let c1 = scalar_in[cell_idx(i, j, k)];
			v = v + (params.rates.z * (c0.x + c1.x) + params.rates.w * (c0.y + c1.y));
		}
		vel_b[f] = v;
	}
	if (i < nx && j < ny) {
		let f = w_idx(i, j, k);
		var w = vel_b[f];
		for (var s = 0u; s < n_src; s = s + 1u) {
			if (k > 0u) { w = w + source_face_half(s, 2u, i, j, k - 1u); }
			if (k < nz) { w = w + source_face_half(s, 2u, i, j, k); }
		}
		vel_b[f] = w;
	}
}
`

// Vorticity confinement runs between buoyancy and the divergence pass, as fluid3d.Domain's does, using scalar_out and vel_a as scratch: scalar advection rewrites the first and the substep's last pass the second. vort_curl stores the curl of the cell-centered velocity of vel_b and its magnitude in scalar_out.
const gpuDomainVortCurlWGSL = `fn cell_u(i: u32, j: u32, k: u32) -> f32 {
	return (vel_b[u_idx(i, j, k)] + vel_b[u_idx(i + 1u, j, k)]) * 0.5;
}

fn cell_v(i: u32, j: u32, k: u32) -> f32 {
	return (vel_b[v_idx(i, j, k)] + vel_b[v_idx(i, j + 1u, k)]) * 0.5;
}

fn cell_w(i: u32, j: u32, k: u32) -> f32 {
	return (vel_b[w_idx(i, j, k)] + vel_b[w_idx(i, j, k + 1u)]) * 0.5;
}

@compute @workgroup_size(4, 4, 4)
fn vort_curl(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i >= nx || j >= ny || k >= nz) {
		return;
	}
	let idx = cell_idx(i, j, k);
	if (i == 0u || j == 0u || k == 0u || i + 1u == nx || j + 1u == ny || k + 1u == nz) {
		scalar_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		return;
	}
	let h = 0.5 * params.inv_h.xyz;
	let dw_dy = (cell_w(i, j + 1u, k) - cell_w(i, j - 1u, k)) * h.y;
	let dv_dz = (cell_v(i, j, k + 1u) - cell_v(i, j, k - 1u)) * h.z;
	let du_dz = (cell_u(i, j, k + 1u) - cell_u(i, j, k - 1u)) * h.z;
	let dw_dx = (cell_w(i + 1u, j, k) - cell_w(i - 1u, j, k)) * h.x;
	let dv_dx = (cell_v(i + 1u, j, k) - cell_v(i - 1u, j, k)) * h.x;
	let du_dy = (cell_u(i, j + 1u, k) - cell_u(i, j - 1u, k)) * h.y;
	let w = vec3<f32>(dw_dy - dv_dz, du_dz - dw_dx, dv_dx - du_dy);
	var mag = 0.0;
	if (w.x != 0.0 || w.y != 0.0 || w.z != 0.0) {
		mag = sqrt((w.x * w.x + w.y * w.y) + w.z * w.z);
	}
	scalar_out[idx] = vec4<f32>(w, mag);
}
`

// vort_force stores the confinement force N x curl * coefficient of each cell in vel_a[3 * cell + axis], N being the normalized gradient of the curl magnitude.
const gpuDomainVortForceWGSL = `@compute @workgroup_size(4, 4, 4)
fn vort_force(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	var f = vec3<f32>(0.0, 0.0, 0.0);
	if (gid.x > 0u && gid.y > 0u && gid.z > 0u && gid.x + 1u < nx && gid.y + 1u < ny && gid.z + 1u < nz) {
		let h = 0.5 * params.inv_h.xyz;
		let plane = nx * ny;
		let g = vec3<f32>(
			(scalar_out[idx + 1u].w - scalar_out[idx - 1u].w) * h.x,
			(scalar_out[idx + nx].w - scalar_out[idx - nx].w) * h.y,
			(scalar_out[idx + plane].w - scalar_out[idx - plane].w) * h.z,
		);
		if (g.x != 0.0 || g.y != 0.0 || g.z != 0.0) {
			let inv_len = 1.0 / (sqrt((g.x * g.x + g.y * g.y) + g.z * g.z) + 1e-5);
			let n = g * inv_len;
			let w = scalar_out[idx].xyz;
			f = vec3<f32>(n.y * w.z - n.z * w.y, n.z * w.x - n.x * w.z, n.x * w.y - n.y * w.x) * params.vort.x;
		}
	}
	vel_a[3u * idx] = f.x;
	vel_a[3u * idx + 1u] = f.y;
	vel_a[3u * idx + 2u] = f.z;
}
`

// vort_apply adds to each interior face the mean force of the two cells it separates, as fluid3d.Domain's execVortApply does.
const gpuDomainVortApplyWGSL = `@compute @workgroup_size(4, 4, 4)
fn vort_apply(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i > nx || j > ny || k > nz) {
		return;
	}
	if (j < ny && k < nz && i > 0u && i < nx) {
		let f = u_idx(i, j, k);
		vel_b[f] = vel_b[f] + (vel_a[3u * cell_idx(i - 1u, j, k)] + vel_a[3u * cell_idx(i, j, k)]) * 0.5;
	}
	if (i < nx && k < nz && j > 0u && j < ny) {
		let f = v_idx(i, j, k);
		vel_b[f] = vel_b[f] + (vel_a[3u * cell_idx(i, j - 1u, k) + 1u] + vel_a[3u * cell_idx(i, j, k) + 1u]) * 0.5;
	}
	if (i < nx && j < ny && k > 0u && k < nz) {
		let f = w_idx(i, j, k);
		vel_b[f] = vel_b[f] + (vel_a[3u * cell_idx(i, j, k - 1u) + 2u] + vel_a[3u * cell_idx(i, j, k) + 2u]) * 0.5;
	}
}
`

// divergence_pass is fluid3d.Domain's execDivInit; with closed walls it reads the wall faces as zero, which is what enforceVelocityBoundaries leaves there, and project_velocity stores that zero.
const gpuDomainDivergenceWGSL = `@compute @workgroup_size(4, 4, 4)
fn divergence_pass(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i >= nx || j >= ny || k >= nz) {
		return;
	}
	let closed = params.dims.w == 0u;
	var u0 = vel_b[u_idx(i, j, k)];
	var u1 = vel_b[u_idx(i + 1u, j, k)];
	var v0 = vel_b[v_idx(i, j, k)];
	var v1 = vel_b[v_idx(i, j + 1u, k)];
	var w0 = vel_b[w_idx(i, j, k)];
	var w1 = vel_b[w_idx(i, j, k + 1u)];
	if (closed) {
		if (i == 0u) { u0 = 0.0; }
		if (i + 1u == nx) { u1 = 0.0; }
		if (j == 0u) { v0 = 0.0; }
		if (j + 1u == ny) { v1 = 0.0; }
		if (k == 0u) { w0 = 0.0; }
		if (k + 1u == nz) { w1 = 0.0; }
	}
	let du = (u1 - u0) * params.inv_h.x;
	let dv = (v1 - v0) * params.inv_h.y;
	let dw = (w1 - w0) * params.inv_h.z;
	let idx = cell_idx(i, j, k);
	div_buf[idx] = (du + dv) + dw;
	press[idx] = 0.0;
}
`

// rbgs_red and rbgs_black are one colour of fluid3d.Domain's red-black Gauss-Seidel sweep with its SOR factor: red updates the cells with i + j + k even from their black neighbours and black the rest, so each pass reads only cells the other colour wrote and the order within a pass does not matter. Each invocation handles one cell of its colour, so the dispatch covers half the rows in X.
const gpuDomainRBGSWGSL = `fn rbgs_cell(gid: vec3<u32>, color: u32) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let j = gid.y;
	let k = gid.z;
	let i = 2u * gid.x + ((j + k + color) & 1u);
	if (i >= nx || j >= ny || k >= nz) {
		return;
	}
	let idx = cell_idx(i, j, k);
	let is_open = params.dims.w != 0u;
	let ax = params.poisson.x;
	let ay = params.poisson.y;
	let az = params.poisson.z;
	let plane = nx * ny;
	var sum = 0.0;
	var diag = 0.0;
	if (i > 0u) {
		sum = sum + ax * press[idx - 1u];
		diag = diag + ax;
	} else if (is_open) {
		diag = diag + ax;
	}
	if (i + 1u < nx) {
		sum = sum + ax * press[idx + 1u];
		diag = diag + ax;
	} else if (is_open) {
		diag = diag + ax;
	}
	if (j > 0u) {
		sum = sum + ay * press[idx - nx];
		diag = diag + ay;
	} else if (is_open) {
		diag = diag + ay;
	}
	if (j + 1u < ny) {
		sum = sum + ay * press[idx + nx];
		diag = diag + ay;
	} else if (is_open) {
		diag = diag + ay;
	}
	if (k > 0u) {
		sum = sum + az * press[idx - plane];
		diag = diag + az;
	} else if (is_open) {
		diag = diag + az;
	}
	if (k + 1u < nz) {
		sum = sum + az * press[idx + plane];
		diag = diag + az;
	} else if (is_open) {
		diag = diag + az;
	}
	if (diag > 0.0) {
		let p_new = (sum - div_buf[idx]) / diag;
		let old = press[idx];
		press[idx] = old + params.dt_inv_h.w * (p_new - old);
	}
}

@compute @workgroup_size(4, 4, 4)
fn rbgs_red(@builtin(global_invocation_id) gid: vec3<u32>) {
	rbgs_cell(gid, 0u);
}

@compute @workgroup_size(4, 4, 4)
fn rbgs_black(@builtin(global_invocation_id) gid: vec3<u32>) {
	rbgs_cell(gid, 1u);
}
`

// project_velocity is fluid3d.Domain's execGradXY and execGradZ followed by enforceVelocityBoundaries: interior faces subtract the pressure gradient, open walls the gradient to zero pressure outside, and closed walls are set to zero.
const gpuDomainProjectWGSL = `@compute @workgroup_size(4, 4, 4)
fn project_velocity(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i > nx || j > ny || k > nz) {
		return;
	}
	let is_open = params.dims.w != 0u;
	if (j < ny && k < nz) {
		let f = u_idx(i, j, k);
		if (i > 0u && i < nx) {
			vel_b[f] = vel_b[f] - (press[cell_idx(i, j, k)] - press[cell_idx(i - 1u, j, k)]) * params.inv_h.x;
		} else if (!is_open) {
			vel_b[f] = 0.0;
		} else if (i == 0u) {
			vel_b[f] = vel_b[f] - press[cell_idx(0u, j, k)] * params.inv_h.x;
		} else {
			vel_b[f] = vel_b[f] - (-press[cell_idx(nx - 1u, j, k)]) * params.inv_h.x;
		}
	}
	if (i < nx && k < nz) {
		let f = v_idx(i, j, k);
		if (j > 0u && j < ny) {
			vel_b[f] = vel_b[f] - (press[cell_idx(i, j, k)] - press[cell_idx(i, j - 1u, k)]) * params.inv_h.y;
		} else if (!is_open) {
			vel_b[f] = 0.0;
		} else if (j == 0u) {
			vel_b[f] = vel_b[f] - press[cell_idx(i, 0u, k)] * params.inv_h.y;
		} else {
			vel_b[f] = vel_b[f] - (-press[cell_idx(i, ny - 1u, k)]) * params.inv_h.y;
		}
	}
	if (i < nx && j < ny) {
		let f = w_idx(i, j, k);
		if (k > 0u && k < nz) {
			vel_b[f] = vel_b[f] - (press[cell_idx(i, j, k)] - press[cell_idx(i, j, k - 1u)]) * params.inv_h.z;
		} else if (!is_open) {
			vel_b[f] = 0.0;
		} else if (k == 0u) {
			vel_b[f] = vel_b[f] - press[cell_idx(i, j, 0u)] * params.inv_h.z;
		} else {
			vel_b[f] = vel_b[f] - (-press[cell_idx(i, j, nz - 1u)]) * params.inv_h.z;
		}
	}
}
`

// advect_scalars is fluid3d.Domain's execAdvectScalars, execDecay and execBurn for one cell: trace back by the mean of the cell's faces in vel_b, sample scalar_in, decay, then burn, writing scalar_out.
const gpuDomainAdvectScalarsWGSL = `@compute @workgroup_size(4, 4, 4)
fn advect_scalars(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i >= nx || j >= ny || k >= nz) {
		return;
	}
	let idx = cell_idx(i, j, k);
	let vx = (vel_b[u_idx(i, j, k)] + vel_b[u_idx(i + 1u, j, k)]) * 0.5;
	let vy = (vel_b[v_idx(i, j, k)] + vel_b[v_idx(i, j + 1u, k)]) * 0.5;
	let vz = (vel_b[w_idx(i, j, k)] + vel_b[w_idx(i, j, k + 1u)]) * 0.5;
	var sc = scalar_in[idx];
	if (vx != 0.0 || vy != 0.0 || vz != 0.0) {
		let sx = f32(i) - vx * params.dt_inv_h.x;
		let sy = f32(j) - vy * params.dt_inv_h.y;
		let sz = f32(k) - vz * params.dt_inv_h.z;
		let max_x = f32(nx - 1u);
		let max_y = f32(ny - 1u);
		let max_z = f32(nz - 1u);
		if (params.dims.w != 0u && !(sx >= -0.5 && sx <= max_x + 0.5 && sy >= -0.5 && sy <= max_y + 0.5 && sz >= -0.5 && sz <= max_z + 0.5)) {
			sc = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		} else {
			sc = sample_scalar_in(sx, sy, sz);
		}
	}

	if (params.forces.z > 0.0) {
		sc.x = sc.x * params.decay.x;
		if (sc.x < 1e-7) { sc.x = 0.0; }
	}
	if (params.forces.w > 0.0) {
		sc.y = sc.y * params.decay.y;
		if (sc.y < 1e-7) { sc.y = 0.0; }
	}
	if (params.pack.z != 0u) {
		if (!(sc.z > 0.0) || sc.y < params.fire.w) {
			sc.w = 0.0;
		} else {
			var burnt = params.decay.z;
			if (sc.z <= burnt) {
				burnt = sc.z;
				sc.z = 0.0;
			} else {
				sc.z = sc.z - burnt;
				if (sc.z < 1e-7) { sc.z = 0.0; }
			}
			sc.x = sc.x + burnt * params.fire.y;
			sc.y = sc.y + burnt * params.fire.z;
			sc.w = clamp_cpu(burnt * params.decay.w, 0.0, 1.0);
		}
	}
	scalar_out[idx] = sc;
}
`

// commit_state copies the substep's velocity faces and scalars back into vel_a and scalar_in, the buffers the next substep, ReadGrids and pack_volume read.
const gpuDomainCommitWGSL = `@compute @workgroup_size(4, 4, 4)
fn commit_state(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x > nx || gid.y > ny || gid.z > nz) {
		return;
	}
	if (gid.y < ny && gid.z < nz) {
		let f = u_idx(gid.x, gid.y, gid.z);
		vel_a[f] = vel_b[f];
	}
	if (gid.x < nx && gid.z < nz) {
		let f = v_idx(gid.x, gid.y, gid.z);
		vel_a[f] = vel_b[f];
	}
	if (gid.x < nx && gid.y < ny) {
		let f = w_idx(gid.x, gid.y, gid.z);
		vel_a[f] = vel_b[f];
	}
	if (gid.x < nx && gid.y < ny && gid.z < nz) {
		let idx = cell_idx(gid.x, gid.y, gid.z);
		scalar_in[idx] = scalar_out[idx];
	}
}
`

const gpuDomainPackVolumeWGSL = `@compute @workgroup_size(4, 4, 4)
fn pack_volume(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let sc = scalar_in[idx];

	// Directional Beer-Lambert self-shadowing transmittance toward params.light.xyz.
	var trans = 1.0;
	let ext = params.light.w;
	let ldir = params.light.xyz;
	let l_len_sq = dot(ldir, ldir);
	if (ext > 0.0 && l_len_sq > 1e-8) {
		let cell_step = ldir * params.inv_h.xyz;
		let dom_step = max(abs(cell_step.x), max(abs(cell_step.y), abs(cell_step.z)));
		if (dom_step > 1e-6) {
			let step_cells = cell_step / dom_step;
			let ds_vec = step_cells / params.inv_h.xyz;
			let ds = length(ds_vec);
			var tau = 0.5 * sc.x * ext * ds;
			var p = vec3<f32>(f32(gid.x), f32(gid.y), f32(gid.z));
			let max_steps = min(max(nx, max(ny, nz)), 64u);
			for (var s = 0u; s < max_steps; s = s + 1u) {
				p = p + step_cells;
				if (p.x < 0.0 || p.x > f32(nx - 1u) || p.y < 0.0 || p.y > f32(ny - 1u) || p.z < 0.0 || p.z > f32(nz - 1u)) {
					break;
				}
				let d_s = sample_scalar_in(p.x, p.y, p.z).x;
				tau = tau + d_s * ext * ds;
				if (tau >= 12.0) {
					break;
				}
			}
			trans = exp(-min(tau, 80.0));
		}
	}

	let base = (gid.z * ny + gid.y) * params.pack.x + gid.x * 2u;
	let rg = f32_to_f16(max(sc.x, 0.0)) | (f32_to_f16(max(sc.y, 0.0)) << 16u);
	let ba = f32_to_f16(clamp(trans, 0.0, 1.0)) | (f32_to_f16(1.0) << 16u);
	pack_out[base] = rg;
	pack_out[base + 1u] = ba;
}
`

// WriteGrid stage bindings: 2 uniform buffers (params, dynamic field slot) + 3 storage buffers (1 ro, 2 rw).
const gpuDomainWriteGridWGSL = gpuDomainTypesWGSL + `
struct WriteField {
	field: vec4<u32>,           // x = GridField index, y = operation (0 = replace, 1 = add, 2 = max; scalar grids only)
}

@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<uniform> wfield: WriteField;
@group(0) @binding(2) var<storage, read> stage: array<f32>;
@group(0) @binding(3) var<storage, read_write> scalar_in: array<vec4<f32>>;
@group(0) @binding(4) var<storage, read_write> vel_a: array<f32>;

fn combine(old: f32, val: f32) -> f32 {
	if (wfield.field.y == 1u) {
		return old + val;
	}
	if (wfield.field.y == 2u) {
		return max(old, val);
	}
	return val;
}

// face_value is the value WriteGrid gives a face from the cell grid at stage offset base: the mean of the two cells it separates, or its only cell's value on the domain wall, as the CPU fallback writes fluid3d.Domain's faces.
fn face_value(base: u32, lo: u32, hi: u32, pos: u32, n_axis: u32) -> f32 {
	if (pos == 0u) {
		return stage[base + hi];
	}
	if (pos == n_axis) {
		return stage[base + lo];
	}
	return 0.5 * (stage[base + lo] + stage[base + hi]);
}

@compute @workgroup_size(4, 4, 4)
fn write_grid(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let i = gid.x;
	let j = gid.y;
	let k = gid.z;
	if (i > nx || j > ny || k > nz) {
		return;
	}
	let f = wfield.field.x;
	let base = f * nx * ny * nz;
	if (f < 4u) {
		if (i >= nx || j >= ny || k >= nz) {
			return;
		}
		let idx = cell_idx(i, j, k);
		let val = stage[base + idx];
		var s = scalar_in[idx];
		if (f == 0u) {
			s.x = combine(s.x, val);
		} else if (f == 1u) {
			s.y = combine(s.y, val);
		} else if (f == 2u) {
			s.z = combine(s.z, val);
		} else {
			s.w = combine(s.w, val);
		}
		scalar_in[idx] = s;
		return;
	}
	if (f == 4u && j < ny && k < nz) {
		vel_a[i + (nx + 1u) * (j + ny * k)] = face_value(base, cell_idx(max(i, 1u) - 1u, j, k), cell_idx(min(i, nx - 1u), j, k), i, nx);
	} else if (f == 5u && i < nx && k < nz) {
		vel_a[params.faces.x + i + nx * (j + (ny + 1u) * k)] = face_value(base, cell_idx(i, max(j, 1u) - 1u, k), cell_idx(i, min(j, ny - 1u), k), j, ny);
	} else if (f == 6u && i < nx && j < ny) {
		vel_a[params.faces.y + i + nx * (j + ny * k)] = face_value(base, cell_idx(i, j, max(k, 1u) - 1u), cell_idx(i, j, min(k, nz - 1u)), k, nz);
	}
}
`

// ReadGridFields stage bindings: 2 uniform buffers (params, dynamic field slot) + 2 storage buffers (1 ro, 1 rw). read_scalar copies one scalar grid out of the interleaved scalars, so a caller that wants one grid reads back 4 bytes per cell.
const gpuDomainReadScalarWGSL = gpuDomainTypesWGSL + `
struct ReadField {
	field: vec4<u32>,           // x = GridField index
}

@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<uniform> rfield: ReadField;
@group(0) @binding(2) var<storage, read> scalar_in: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read_write> read_out: array<f32>;

@compute @workgroup_size(4, 4, 4)
fn read_scalar(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let s = scalar_in[idx];
	let f = rfield.field.x;
	var val = s.x;
	if (f == 1u) {
		val = s.y;
	} else if (f == 2u) {
		val = s.z;
	} else if (f == 3u) {
		val = s.w;
	}
	read_out[f * nx * ny * nz + idx] = val;
}
`
