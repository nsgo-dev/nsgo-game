package gpufluid

// WGSL compute shaders for GPULiquidDomain (3D FLIP/PIC liquid solver).
// Each compute pass is compiled with only the bind group declarations required
// by its stage (p2g, extrapolate, pressure, or advect/pack) so every pipeline
// binds at most 8 storage buffers (matching WebGPU, D3D11 cs_5_0, and OpenGL 4.3 limits).

const gpuLiquidTypesWGSL = `struct LiquidParams {
	dims: vec4<u32>,            // x = nx, y = ny, z = nz, w = particleCount
	size_dt: vec4<f32>,         // xyz = size, w = dt
	inv_h: vec4<f32>,           // xyz = invHx, invHy, invHz, w = minH
	half_pic: vec4<f32>,        // xyz = halfSize, w = picBlend
	gravity_rest: vec4<f32>,    // xyz = gravity, w = restWeight (ppa^3)
	pack: vec4<u32>,            // x = rowU32, y = nCells, z = 0, w = 0
}

struct LiquidParticle {
	pos_pad: vec4<f32>,         // xyz = pos in domain-local meters, w = active (1)
	vel_pad: vec4<f32>,         // xyz = vel in m/s, w = 0
}

// Fixed-point P2G accumulation envelope:
// FIXED_SCALE = 256 and per-axis speed clamp = 64 m/s yield a maximum per-particle
// contribution of +/-16,384, allowing >131,000 full-speed particles in one voxel
// without signed i32 wraparound while keeping ~0.004 m/s quantization resolution.
const FIXED_SCALE: f32 = 256.0;
const INV_FIXED_SCALE: f32 = 1.0 / 256.0;
const MAX_P2G_SPEED: f32 = 64.0;

fn cell_idx(x: u32, y: u32, z: u32) -> u32 {
	return x + params.dims.x * (y + params.dims.y * z);
}

fn grid_coord(p: vec3<f32>) -> vec3<f32> {
	return (p + params.half_pic.xyz) * params.inv_h.xyz;
}
`

// Stage 1 bindings (clear_grid, p2g_splat, norm_and_forces): 7 storage buffers (5 rw, 2 ro).
const gpuLiquidP2GBindingsWGSL = gpuLiquidTypesWGSL + `
@group(0) @binding(0) var<uniform> params: LiquidParams;
@group(0) @binding(1) var<storage, read> particles: array<LiquidParticle>;
@group(0) @binding(2) var<storage, read_write> accum_vel: array<atomic<i32>>;
@group(0) @binding(3) var<storage, read_write> accum_w: array<atomic<u32>>;
@group(0) @binding(4) var<storage, read_write> vel_grid: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read_write> saved_vel: array<vec4<f32>>;
@group(0) @binding(6) var<storage, read_write> liquid_mask: array<f32>;
@group(0) @binding(7) var<storage, read> solid_phi: array<f32>;

fn is_solid_cell(x: u32, y: u32, z: u32) -> bool {
	return solid_phi[cell_idx(x, y, z)] < 0.0;
}
`

// Stage 2 bindings (extrapolate_vel): 3 storage buffers (1 rw, 2 ro).
const gpuLiquidExtrapolateBindingsWGSL = gpuLiquidTypesWGSL + `
@group(0) @binding(0) var<uniform> params: LiquidParams;
@group(0) @binding(1) var<storage, read> vel_in: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read_write> vel_out: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read> solid_phi: array<f32>;

fn is_solid_cell(x: u32, y: u32, z: u32) -> bool {
	return solid_phi[cell_idx(x, y, z)] < 0.0;
}
`

// Stage 3 bindings (liquid_divergence, liquid_jacobi, liquid_project): 6 storage buffers (4 rw, 2 ro).
const gpuLiquidPressureBindingsWGSL = gpuLiquidTypesWGSL + `
@group(0) @binding(0) var<uniform> params: LiquidParams;
@group(0) @binding(1) var<storage, read_write> vel_grid: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read> liquid_mask: array<f32>;
@group(0) @binding(3) var<storage, read> solid_phi: array<f32>;
@group(0) @binding(4) var<storage, read_write> div_buf: array<f32>;
@group(0) @binding(5) var<storage, read_write> press_in: array<f32>;
@group(0) @binding(6) var<storage, read_write> press_out: array<f32>;

fn is_solid_cell(x: u32, y: u32, z: u32) -> bool {
	return solid_phi[cell_idx(x, y, z)] < 0.0;
}
`

// Stage 4 bindings (g2p_advect, pack_liquid_sdf): 6 storage buffers (2 rw, 4 ro).
const gpuLiquidAdvectPackBindingsWGSL = gpuLiquidTypesWGSL + `
@group(0) @binding(0) var<uniform> params: LiquidParams;
@group(0) @binding(1) var<storage, read_write> particles: array<LiquidParticle>;
@group(0) @binding(2) var<storage, read> vel_grid: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read> saved_vel: array<vec4<f32>>;
@group(0) @binding(4) var<storage, read> liquid_mask: array<f32>;
@group(0) @binding(5) var<storage, read> solid_phi: array<f32>;
@group(0) @binding(6) var<storage, read_write> pack_out: array<u32>;

fn sample_vel_grid(g: vec3<f32>) -> vec3<f32> {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let fx = clamp(g.x - 0.5, 0.0, f32(nx - 1u));
	let fy = clamp(g.y - 0.5, 0.0, f32(ny - 1u));
	let fz = clamp(g.z - 0.5, 0.0, f32(nz - 1u));
	let x0 = u32(floor(fx));
	let y0 = u32(floor(fy));
	let z0 = u32(floor(fz));
	let x1 = min(x0 + 1u, nx - 1u);
	let y1 = min(y0 + 1u, ny - 1u);
	let z1 = min(z0 + 1u, nz - 1u);
	let tx = fx - f32(x0);
	let ty = fy - f32(y0);
	let tz = fz - f32(z0);

	let c000 = vel_grid[cell_idx(x0, y0, z0)].xyz;
	let c100 = vel_grid[cell_idx(x1, y0, z0)].xyz;
	let c010 = vel_grid[cell_idx(x0, y1, z0)].xyz;
	let c110 = vel_grid[cell_idx(x1, y1, z0)].xyz;
	let c001 = vel_grid[cell_idx(x0, y0, z1)].xyz;
	let c101 = vel_grid[cell_idx(x1, y0, z1)].xyz;
	let c011 = vel_grid[cell_idx(x0, y1, z1)].xyz;
	let c111 = vel_grid[cell_idx(x1, y1, z1)].xyz;
	return mix(mix(mix(c000, c100, tx), mix(c010, c110, tx), ty), mix(mix(c001, c101, tx), mix(c011, c111, tx), ty), tz);
}

fn sample_saved_vel(g: vec3<f32>) -> vec3<f32> {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let fx = clamp(g.x - 0.5, 0.0, f32(nx - 1u));
	let fy = clamp(g.y - 0.5, 0.0, f32(ny - 1u));
	let fz = clamp(g.z - 0.5, 0.0, f32(nz - 1u));
	let x0 = u32(floor(fx));
	let y0 = u32(floor(fy));
	let z0 = u32(floor(fz));
	let x1 = min(x0 + 1u, nx - 1u);
	let y1 = min(y0 + 1u, ny - 1u);
	let z1 = min(z0 + 1u, nz - 1u);
	let tx = fx - f32(x0);
	let ty = fy - f32(y0);
	let tz = fz - f32(z0);

	let c000 = saved_vel[cell_idx(x0, y0, z0)].xyz;
	let c100 = saved_vel[cell_idx(x1, y0, z0)].xyz;
	let c010 = saved_vel[cell_idx(x0, y1, z0)].xyz;
	let c110 = saved_vel[cell_idx(x1, y1, z0)].xyz;
	let c001 = saved_vel[cell_idx(x0, y0, z1)].xyz;
	let c101 = saved_vel[cell_idx(x1, y0, z1)].xyz;
	let c011 = saved_vel[cell_idx(x0, y1, z1)].xyz;
	let c111 = saved_vel[cell_idx(x1, y1, z1)].xyz;
	return mix(mix(mix(c000, c100, tx), mix(c010, c110, tx), ty), mix(mix(c001, c101, tx), mix(c011, c111, tx), ty), tz);
}

fn sample_solid_phi(g: vec3<f32>) -> f32 {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	let fx = clamp(g.x - 0.5, 0.0, f32(nx - 1u));
	let fy = clamp(g.y - 0.5, 0.0, f32(ny - 1u));
	let fz = clamp(g.z - 0.5, 0.0, f32(nz - 1u));
	let x0 = u32(floor(fx));
	let y0 = u32(floor(fy));
	let z0 = u32(floor(fz));
	let x1 = min(x0 + 1u, nx - 1u);
	let y1 = min(y0 + 1u, ny - 1u);
	let z1 = min(z0 + 1u, nz - 1u);
	let tx = fx - f32(x0);
	let ty = fy - f32(y0);
	let tz = fz - f32(z0);

	let c000 = solid_phi[cell_idx(x0, y0, z0)];
	let c100 = solid_phi[cell_idx(x1, y0, z0)];
	let c010 = solid_phi[cell_idx(x0, y1, z0)];
	let c110 = solid_phi[cell_idx(x1, y1, z0)];
	let c001 = solid_phi[cell_idx(x0, y0, z1)];
	let c101 = solid_phi[cell_idx(x1, y0, z1)];
	let c011 = solid_phi[cell_idx(x0, y1, z1)];
	let c111 = solid_phi[cell_idx(x1, y1, z1)];
	return mix(mix(mix(c000, c100, tx), mix(c010, c110, tx), ty), mix(mix(c001, c101, tx), mix(c011, c111, tx), ty), tz);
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

const gpuLiquidClearWGSL = `@compute @workgroup_size(4, 4, 4)
fn clear_grid(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	atomicStore(&accum_vel[idx * 3u + 0u], 0);
	atomicStore(&accum_vel[idx * 3u + 1u], 0);
	atomicStore(&accum_vel[idx * 3u + 2u], 0);
	atomicStore(&accum_w[idx], 0u);
	vel_grid[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	saved_vel[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	liquid_mask[idx] = 0.0;
}
`

const gpuLiquidP2GWGSL = `@compute @workgroup_size(64)
fn p2g_splat(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i >= params.dims.w) {
		return;
	}
	let p = particles[i];
	let g = grid_coord(p.pos_pad.xyz);
	let nx = i32(params.dims.x);
	let ny = i32(params.dims.y);
	let nz = i32(params.dims.z);
	let gx = g.x - 0.5;
	let gy = g.y - 0.5;
	let gz = g.z - 0.5;
	let i0 = i32(floor(gx));
	let j0 = i32(floor(gy));
	let k0 = i32(floor(gz));
	let tx = gx - f32(i0);
	let ty = gy - f32(j0);
	let tz = gz - f32(k0);
	let vel = clamp(p.vel_pad.xyz, vec3<f32>(-MAX_P2G_SPEED), vec3<f32>(MAX_P2G_SPEED));

	for (var dk = 0; dk < 2; dk = dk + 1) {
		let k = clamp(k0 + dk, 0, nz - 1);
		var wz = tz;
		if (dk == 0) { wz = 1.0 - tz; }
		for (var dj = 0; dj < 2; dj = dj + 1) {
			let j = clamp(j0 + dj, 0, ny - 1);
			var wy = ty;
			if (dj == 0) { wy = 1.0 - ty; }
			for (var di = 0; di < 2; di = di + 1) {
				let ix = clamp(i0 + di, 0, nx - 1);
				var wx = tx;
				if (di == 0) { wx = 1.0 - tx; }
				let w = wx * wy * wz;
				if (w <= 0.0) {
					continue;
				}
				let qw = u32(round(w * FIXED_SCALE));
				if (qw == 0u) {
					continue;
				}
				let c = cell_idx(u32(ix), u32(j), u32(k));
				let qx = i32(round(vel.x * w * FIXED_SCALE));
				let qy = i32(round(vel.y * w * FIXED_SCALE));
				let qz = i32(round(vel.z * w * FIXED_SCALE));
				atomicAdd(&accum_w[c], qw);
				atomicAdd(&accum_vel[c * 3u + 0u], qx);
				atomicAdd(&accum_vel[c * 3u + 1u], qy);
				atomicAdd(&accum_vel[c * 3u + 2u], qz);
			}
		}
	}
}
`

const gpuLiquidNormForcesWGSL = `@compute @workgroup_size(4, 4, 4)
fn norm_and_forces(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let qw = atomicLoad(&accum_w[idx]);
	let solid = is_solid_cell(gid.x, gid.y, gid.z);
	if (qw == 0u || solid) {
		vel_grid[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		saved_vel[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		liquid_mask[idx] = 0.0;
		return;
	}
	let wf = f32(qw) * INV_FIXED_SCALE;
	let vx = f32(atomicLoad(&accum_vel[idx * 3u + 0u])) * INV_FIXED_SCALE / wf;
	let vy = f32(atomicLoad(&accum_vel[idx * 3u + 1u])) * INV_FIXED_SCALE / wf;
	let vz = f32(atomicLoad(&accum_vel[idx * 3u + 2u])) * INV_FIXED_SCALE / wf;
	let v_old = vec3<f32>(vx, vy, vz);
	saved_vel[idx] = vec4<f32>(v_old, 1.0);

	var v = v_old + params.gravity_rest.xyz * params.size_dt.w;
	if (gid.x == 0u && v.x < 0.0) { v.x = 0.0; }
	if (gid.x == nx - 1u && v.x > 0.0) { v.x = 0.0; }
	if (gid.y == 0u && v.y < 0.0) { v.y = 0.0; }
	if (gid.y == ny - 1u && v.y > 0.0) { v.y = 0.0; }
	if (gid.z == 0u && v.z < 0.0) { v.z = 0.0; }
	if (gid.z == nz - 1u && v.z > 0.0) { v.z = 0.0; }

	vel_grid[idx] = vec4<f32>(v, 1.0);
	liquid_mask[idx] = wf;
}
`

const gpuLiquidExtrapolateWGSL = `@compute @workgroup_size(4, 4, 4)
fn extrapolate_vel(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	if (is_solid_cell(gid.x, gid.y, gid.z)) {
		vel_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		return;
	}
	let cur = vel_in[idx];
	if (cur.w > 0.5) {
		vel_out[idx] = cur;
		return;
	}
	var sum = vec3<f32>(0.0, 0.0, 0.0);
	var cnt = 0.0;
	if (gid.x > 0u && !is_solid_cell(gid.x - 1u, gid.y, gid.z)) {
		let nb = vel_in[cell_idx(gid.x - 1u, gid.y, gid.z)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (gid.x + 1u < nx && !is_solid_cell(gid.x + 1u, gid.y, gid.z)) {
		let nb = vel_in[cell_idx(gid.x + 1u, gid.y, gid.z)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (gid.y > 0u && !is_solid_cell(gid.x, gid.y - 1u, gid.z)) {
		let nb = vel_in[cell_idx(gid.x, gid.y - 1u, gid.z)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (gid.y + 1u < ny && !is_solid_cell(gid.x, gid.y + 1u, gid.z)) {
		let nb = vel_in[cell_idx(gid.x, gid.y + 1u, gid.z)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (gid.z > 0u && !is_solid_cell(gid.x, gid.y, gid.z - 1u)) {
		let nb = vel_in[cell_idx(gid.x, gid.y, gid.z - 1u)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (gid.z + 1u < nz && !is_solid_cell(gid.x, gid.y, gid.z + 1u)) {
		let nb = vel_in[cell_idx(gid.x, gid.y, gid.z + 1u)];
		if (nb.w > 0.5) { sum = sum + nb.xyz; cnt = cnt + 1.0; }
	}
	if (cnt > 0.0) {
		vel_out[idx] = vec4<f32>(sum / cnt, 1.0);
	} else {
		vel_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
}
`

const gpuLiquidDivWGSL = `@compute @workgroup_size(4, 4, 4)
fn liquid_divergence(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	press_in[idx] = 0.0;
	press_out[idx] = 0.0;
	let w = liquid_mask[idx];
	if (w <= 0.0) {
		div_buf[idx] = 0.0;
		return;
	}
	// Adjacent air cells hold extrapolated free-surface velocities (from extrapolate_vel);
	// only solid obstacles and outer domain walls enforce zero normal velocity.
	var vx_l = 0.0;
	if (gid.x > 0u && !is_solid_cell(gid.x - 1u, gid.y, gid.z)) { vx_l = vel_grid[cell_idx(gid.x - 1u, gid.y, gid.z)].x; }
	var vx_r = 0.0;
	if (gid.x + 1u < nx && !is_solid_cell(gid.x + 1u, gid.y, gid.z)) { vx_r = vel_grid[cell_idx(gid.x + 1u, gid.y, gid.z)].x; }
	var vy_d = 0.0;
	if (gid.y > 0u && !is_solid_cell(gid.x, gid.y - 1u, gid.z)) { vy_d = vel_grid[cell_idx(gid.x, gid.y - 1u, gid.z)].y; }
	var vy_u = 0.0;
	if (gid.y + 1u < ny && !is_solid_cell(gid.x, gid.y + 1u, gid.z)) { vy_u = vel_grid[cell_idx(gid.x, gid.y + 1u, gid.z)].y; }
	var vz_b = 0.0;
	if (gid.z > 0u && !is_solid_cell(gid.x, gid.y, gid.z - 1u)) { vz_b = vel_grid[cell_idx(gid.x, gid.y, gid.z - 1u)].z; }
	var vz_f = 0.0;
	if (gid.z + 1u < nz && !is_solid_cell(gid.x, gid.y, gid.z + 1u)) { vz_f = vel_grid[cell_idx(gid.x, gid.y, gid.z + 1u)].z; }

	let div = 0.5 * ((vx_r - vx_l) * params.inv_h.x + (vy_u - vy_d) * params.inv_h.y + (vz_f - vz_b) * params.inv_h.z);
	let rest = max(params.gravity_rest.w, 1.0);
	let excess = clamp(w / rest - 1.0, 0.0, 1.0);
	let target = 0.5 * excess / max(params.size_dt.w, 1e-4);
	div_buf[idx] = div - target;
}
`

const gpuLiquidJacobiWGSL = `@compute @workgroup_size(4, 4, 4)
fn liquid_jacobi(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	if (liquid_mask[idx] <= 0.0) {
		press_out[idx] = 0.0;
		return;
	}
	let ax = params.inv_h.x * params.inv_h.x;
	let ay = params.inv_h.y * params.inv_h.y;
	let az = params.inv_h.z * params.inv_h.z;
	var sum = -div_buf[idx];
	var diag = 0.0;

	if (gid.x > 0u && !is_solid_cell(gid.x - 1u, gid.y, gid.z)) {
		diag = diag + ax;
		if (liquid_mask[cell_idx(gid.x - 1u, gid.y, gid.z)] > 0.0) {
			sum = sum + ax * press_in[cell_idx(gid.x - 1u, gid.y, gid.z)];
		}
	}
	if (gid.x + 1u < nx && !is_solid_cell(gid.x + 1u, gid.y, gid.z)) {
		diag = diag + ax;
		if (liquid_mask[cell_idx(gid.x + 1u, gid.y, gid.z)] > 0.0) {
			sum = sum + ax * press_in[cell_idx(gid.x + 1u, gid.y, gid.z)];
		}
	}
	if (gid.y > 0u && !is_solid_cell(gid.x, gid.y - 1u, gid.z)) {
		diag = diag + ay;
		if (liquid_mask[cell_idx(gid.x, gid.y - 1u, gid.z)] > 0.0) {
			sum = sum + ay * press_in[cell_idx(gid.x, gid.y - 1u, gid.z)];
		}
	}
	if (gid.y + 1u < ny && !is_solid_cell(gid.x, gid.y + 1u, gid.z)) {
		diag = diag + ay;
		if (liquid_mask[cell_idx(gid.x, gid.y + 1u, gid.z)] > 0.0) {
			sum = sum + ay * press_in[cell_idx(gid.x, gid.y + 1u, gid.z)];
		}
	}
	if (gid.z > 0u && !is_solid_cell(gid.x, gid.y, gid.z - 1u)) {
		diag = diag + az;
		if (liquid_mask[cell_idx(gid.x, gid.y, gid.z - 1u)] > 0.0) {
			sum = sum + az * press_in[cell_idx(gid.x, gid.y, gid.z - 1u)];
		}
	}
	if (gid.z + 1u < nz && !is_solid_cell(gid.x, gid.y, gid.z + 1u)) {
		diag = diag + az;
		if (liquid_mask[cell_idx(gid.x, gid.y, gid.z + 1u)] > 0.0) {
			sum = sum + az * press_in[cell_idx(gid.x, gid.y, gid.z + 1u)];
		}
	}

	if (diag > 0.0) {
		press_out[idx] = sum / diag;
	} else {
		press_out[idx] = 0.0;
	}
}
`

const gpuLiquidProjectWGSL = `@compute @workgroup_size(4, 4, 4)
fn liquid_project(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	if (liquid_mask[idx] <= 0.0) {
		// Clear valid flag on air/solid cells so post-projection extrapolate_vel
		// propagates only the newly projected liquid velocities into air.
		vel_grid[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		return;
	}
	let p_c = press_in[idx];

	var px_l = p_c;
	if (gid.x > 0u && !is_solid_cell(gid.x - 1u, gid.y, gid.z)) { px_l = press_in[cell_idx(gid.x - 1u, gid.y, gid.z)]; }
	var px_r = p_c;
	if (gid.x + 1u < nx && !is_solid_cell(gid.x + 1u, gid.y, gid.z)) { px_r = press_in[cell_idx(gid.x + 1u, gid.y, gid.z)]; }
	var py_d = p_c;
	if (gid.y > 0u && !is_solid_cell(gid.x, gid.y - 1u, gid.z)) { py_d = press_in[cell_idx(gid.x, gid.y - 1u, gid.z)]; }
	var py_u = p_c;
	if (gid.y + 1u < ny && !is_solid_cell(gid.x, gid.y + 1u, gid.z)) { py_u = press_in[cell_idx(gid.x, gid.y + 1u, gid.z)]; }
	var pz_b = p_c;
	if (gid.z > 0u && !is_solid_cell(gid.x, gid.y, gid.z - 1u)) { pz_b = press_in[cell_idx(gid.x, gid.y, gid.z - 1u)]; }
	var pz_f = p_c;
	if (gid.z + 1u < nz && !is_solid_cell(gid.x, gid.y, gid.z + 1u)) { pz_f = press_in[cell_idx(gid.x, gid.y, gid.z + 1u)]; }

	var v = vel_grid[idx].xyz;
	v.x = v.x - 0.5 * (px_r - px_l) * params.inv_h.x;
	v.y = v.y - 0.5 * (py_u - py_d) * params.inv_h.y;
	v.z = v.z - 0.5 * (pz_f - pz_b) * params.inv_h.z;

	if (gid.x == 0u && v.x < 0.0) { v.x = 0.0; }
	if (gid.x == nx - 1u && v.x > 0.0) { v.x = 0.0; }
	if (gid.y == 0u && v.y < 0.0) { v.y = 0.0; }
	if (gid.y == ny - 1u && v.y > 0.0) { v.y = 0.0; }
	if (gid.z == 0u && v.z < 0.0) { v.z = 0.0; }
	if (gid.z == nz - 1u && v.z > 0.0) { v.z = 0.0; }
	vel_grid[idx] = vec4<f32>(v, 1.0);
}
`

const gpuLiquidG2PAdvectWGSL = `@compute @workgroup_size(64)
fn g2p_advect(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i >= params.dims.w) {
		return;
	}
	var p = particles[i];
	let pos0 = p.pos_pad.xyz;
	let g0 = grid_coord(pos0);
	let v_new = sample_vel_grid(g0);
	let v_old = sample_saved_vel(g0);
	let flip = p.vel_pad.xyz + (v_new - v_old);
	var vel = mix(flip, v_new, params.half_pic.w);

	let dt = params.size_dt.w;
	let mid = pos0 + vel * (0.5 * dt);
	let v_mid = sample_vel_grid(grid_coord(mid));
	var pos = pos0 + v_mid * dt;

	// Clamp to domain walls.
	let eps = (1.0 / params.inv_h.xyz) * 0.001;
	let lo = -params.half_pic.xyz + eps;
	let hi = params.half_pic.xyz - eps;
	if (pos.x < lo.x) { pos.x = lo.x; vel.x = max(vel.x, 0.0); }
	if (pos.x > hi.x) { pos.x = hi.x; vel.x = min(vel.x, 0.0); }
	if (pos.y < lo.y) { pos.y = lo.y; vel.y = max(vel.y, 0.0); }
	if (pos.y > hi.y) { pos.y = hi.y; vel.y = min(vel.y, 0.0); }
	if (pos.z < lo.z) { pos.z = lo.z; vel.z = max(vel.z, 0.0); }
	if (pos.z > hi.z) { pos.z = hi.z; vel.z = min(vel.z, 0.0); }

	// Push out of sampled obstacle SDF.
	let margin = 0.05 * params.inv_h.w;
	let g_cur = grid_coord(pos);
	let phi = sample_solid_phi(g_cur);
	if (phi < 0.0) {
		let nx_g = (sample_solid_phi(g_cur + vec3<f32>(0.5, 0.0, 0.0)) - sample_solid_phi(g_cur - vec3<f32>(0.5, 0.0, 0.0))) * params.inv_h.x;
		let ny_g = (sample_solid_phi(g_cur + vec3<f32>(0.0, 0.5, 0.0)) - sample_solid_phi(g_cur - vec3<f32>(0.0, 0.5, 0.0))) * params.inv_h.y;
		let nz_g = (sample_solid_phi(g_cur + vec3<f32>(0.0, 0.0, 0.5)) - sample_solid_phi(g_cur - vec3<f32>(0.0, 0.0, 0.5))) * params.inv_h.z;
		let grad = vec3<f32>(nx_g, ny_g, nz_g);
		let gl = length(grad);
		if (gl > 1e-6) {
			let n = grad / gl;
			pos = clamp(pos + n * (margin - phi), lo, hi);
			let vn = dot(vel, n);
			if (vn < 0.0) {
				vel = vel - n * vn;
			}
		} else {
			pos = pos0;
		}
	}

	p.pos_pad = vec4<f32>(pos, p.pos_pad.w);
	p.vel_pad = vec4<f32>(vel, 0.0);
	particles[i] = p;
}
`

const gpuLiquidPackSDFWGSL = `@compute @workgroup_size(4, 4, 4)
fn pack_liquid_sdf(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let rest = max(params.gravity_rest.w, 1.0);
	let occ = clamp(liquid_mask[idx] / rest, 0.0, 2.0);
	let h = params.inv_h.w;

	// Compute smooth signed distance estimate around the free surface (negative inside liquid, positive in air).
	var sdf = 2.0 * h;
	if (occ > 0.0) {
		var has_air_nb = false;
		if (gid.x > 0u && liquid_mask[cell_idx(gid.x - 1u, gid.y, gid.z)] <= 0.0) { has_air_nb = true; }
		if (gid.x + 1u < nx && liquid_mask[cell_idx(gid.x + 1u, gid.y, gid.z)] <= 0.0) { has_air_nb = true; }
		if (gid.y > 0u && liquid_mask[cell_idx(gid.x, gid.y - 1u, gid.z)] <= 0.0) { has_air_nb = true; }
		if (gid.y + 1u < ny && liquid_mask[cell_idx(gid.x, gid.y + 1u, gid.z)] <= 0.0) { has_air_nb = true; }
		if (gid.z > 0u && liquid_mask[cell_idx(gid.x, gid.y, gid.z - 1u)] <= 0.0) { has_air_nb = true; }
		if (gid.z + 1u < nz && liquid_mask[cell_idx(gid.x, gid.y, gid.z + 1u)] <= 0.0) { has_air_nb = true; }
		if (has_air_nb) {
			sdf = -0.5 * h * clamp(occ, 0.1, 1.0);
		} else {
			sdf = -1.5 * h;
		}
	} else {
		var has_liq_nb = false;
		if (gid.x > 0u && liquid_mask[cell_idx(gid.x - 1u, gid.y, gid.z)] > 0.0) { has_liq_nb = true; }
		if (gid.x + 1u < nx && liquid_mask[cell_idx(gid.x + 1u, gid.y, gid.z)] > 0.0) { has_liq_nb = true; }
		if (gid.y > 0u && liquid_mask[cell_idx(gid.x, gid.y - 1u, gid.z)] > 0.0) { has_liq_nb = true; }
		if (gid.y + 1u < ny && liquid_mask[cell_idx(gid.x, gid.y + 1u, gid.z)] > 0.0) { has_liq_nb = true; }
		if (gid.z > 0u && liquid_mask[cell_idx(gid.x, gid.y, gid.z - 1u)] > 0.0) { has_liq_nb = true; }
		if (gid.z + 1u < nz && liquid_mask[cell_idx(gid.x, gid.y, gid.z + 1u)] > 0.0) { has_liq_nb = true; }
		if (has_liq_nb) {
			sdf = 0.5 * h;
		}
	}

	let base = (gid.z * ny + gid.y) * params.pack.x + gid.x * 2u;
	let rg = f32_to_f16(sdf) | (f32_to_f16(clamp(occ, 0.0, 1.0)) << 16u);
	let ba = f32_to_f16(0.0) | (f32_to_f16(1.0) << 16u);
	pack_out[base] = rg;
	pack_out[base + 1u] = ba;
}
`
