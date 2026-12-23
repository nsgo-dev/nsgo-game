package gpufluid

// WGSL compute shaders for GPUDomain (3D Eulerian smoke/fire solver).
// Each compute pass is compiled with only the bind group declarations required
// by its stage (sim or pack) so every pipeline binds at most 8 storage buffers
// (matching WebGPU, D3D11 cs_5_0, and OpenGL 4.3 limits).

const gpuDomainTypesWGSL = `struct FluidParams {
	dims: vec4<u32>,            // x = nx, y = ny, z = nz, w = boundary (0=closed, 1=open)
	size_dt: vec4<f32>,         // xyz = domain size, w = subDt
	inv_h: vec4<f32>,           // xyz = invDx, invDy, invDz, w = vorticity
	forces: vec4<f32>,          // x = buoyancy, y = heatBuoyancy, z = dissipation, w = cooling
	fire: vec4<f32>,            // x = reactionSpeed, y = flameSmoke, z = flameHeat, w = ignition
	light: vec4<f32>,           // xyz = unit localToLight, w = extinction
	pack: vec4<u32>,            // x = rowU32, y = nSources, z = fireEnabled, w = 0
}

struct GPUSource {
	m0: vec4<f32>,              // DomainToSource column 0
	m1: vec4<f32>,              // DomainToSource column 1
	m2: vec4<f32>,              // DomainToSource column 2
	m3: vec4<f32>,              // DomainToSource column 3
	vel_rate: vec4<f32>,        // xyz = velocity, w = rate (EmitAdd) or density (EmitReplace)
	temp_fuel: vec4<f32>,       // x = temperature, y = fuel, z = shape (0=sphere, 1=box, 2=mask), w = mode (0=add, 1=replace)
	extra: vec4<u32>,           // z = first mask weight in masks (SourceMask only)
}

struct SourceBlock {
	items: array<GPUSource, 16>,
}

fn cell_idx(x: u32, y: u32, z: u32) -> u32 {
	return x + params.dims.x * (y + params.dims.y * z);
}
`

// Simulation stage bindings: 2 uniform buffers + 8 storage buffers (<= 8).
const gpuDomainSimBindingsWGSL = gpuDomainTypesWGSL + `
@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<uniform> sources: SourceBlock;
@group(0) @binding(2) var<storage, read_write> vel_in: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read_write> vel_out: array<vec4<f32>>;
@group(0) @binding(4) var<storage, read_write> scalar_in: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read_write> scalar_out: array<vec4<f32>>;
@group(0) @binding(6) var<storage, read_write> div_buf: array<f32>;
@group(0) @binding(7) var<storage, read_write> press_in: array<f32>;
@group(0) @binding(8) var<storage, read_write> press_out: array<f32>;
@group(0) @binding(9) var<storage, read> masks: array<f32>;

fn sample_vel_in(fx: f32, fy: f32, fz: f32) -> vec3<f32> {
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

	let c000 = vel_in[cell_idx(x0, y0, z0)].xyz;
	let c100 = vel_in[cell_idx(x1, y0, z0)].xyz;
	let c010 = vel_in[cell_idx(x0, y1, z0)].xyz;
	let c110 = vel_in[cell_idx(x1, y1, z0)].xyz;
	let c001 = vel_in[cell_idx(x0, y0, z1)].xyz;
	let c101 = vel_in[cell_idx(x1, y0, z1)].xyz;
	let c011 = vel_in[cell_idx(x0, y1, z1)].xyz;
	let c111 = vel_in[cell_idx(x1, y1, z1)].xyz;

	let c00 = mix(c000, c100, tx);
	let c10 = mix(c010, c110, tx);
	let c01 = mix(c001, c101, tx);
	let c11 = mix(c011, c111, tx);
	return mix(mix(c00, c10, ty), mix(c01, c11, ty), tz);
}

fn sample_scalar_in(fx: f32, fy: f32, fz: f32) -> vec4<f32> {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (params.dims.w != 0u) {
		if (fx < -0.5 || fx > f32(nx) - 0.5 || fy < -0.5 || fy > f32(ny) - 0.5 || fz < -0.5 || fz > f32(nz) - 0.5) {
			return vec4<f32>(0.0, 0.0, 0.0, 0.0);
		}
	}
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
		let t = clamp(dist * 10.0, 0.0, 1.0);
		return t * t * (3.0 - 2.0 * t);
	}
	let s = q * 2.0;
	let r2 = dot(s, s);
	if (r2 >= 1.0) {
		return 0.0;
	}
	if (r2 <= 0.36) {
		return 1.0;
	}
	let t = clamp((1.0 - r2) * 1.5625, 0.0, 1.0);
	return t * t * (3.0 - 2.0 * t);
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

const gpuDomainClearWGSL = `@compute @workgroup_size(4, 4, 4)
fn clear_domain(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	vel_in[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	vel_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	scalar_in[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	scalar_out[idx] = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	div_buf[idx] = 0.0;
	press_in[idx] = 0.0;
	press_out[idx] = 0.0;
}
`

const gpuDomainAdvectVelSourcesWGSL = `@compute @workgroup_size(4, 4, 4)
fn advect_vel_sources(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let dt = params.size_dt.w;
	let cur_v = vel_in[idx].xyz;
	let bx = f32(gid.x) - cur_v.x * dt * params.inv_h.x;
	let by = f32(gid.y) - cur_v.y * dt * params.inv_h.y;
	let bz = f32(gid.z) - cur_v.z * dt * params.inv_h.z;
	var v = sample_vel_in(bx, by, bz);

	var sc = scalar_in[idx];
	let p_dom = vec3<f32>(
		(f32(gid.x) + 0.5) / f32(nx) - 0.5,
		(f32(gid.y) + 0.5) / f32(ny) - 0.5,
		(f32(gid.z) + 0.5) / f32(nz) - 0.5,
	);
	let heat_rate = 60.0 * dt;
	let heat_alpha = heat_rate / (1.0 + heat_rate);
	let vel_rate = 10.0 * dt;
	let vel_alpha = vel_rate / (1.0 + vel_rate);

	for (var s = 0u; s < params.pack.y; s = s + 1u) {
		let src = sources.items[s];
		var falloff = 0.0;
		if (src.temp_fuel.z > 1.5) {
			falloff = masks[src.extra.z + idx];
		} else {
			let q = src.m0.xyz * p_dom.x + src.m1.xyz * p_dom.y + src.m2.xyz * p_dom.z + src.m3.xyz;
			falloff = source_falloff(src.temp_fuel.z, q);
		}
		if (falloff <= 0.0) {
			continue;
		}
		if (src.temp_fuel.w > 0.5) {
			let target_d = src.vel_rate.w * falloff;
			if (target_d > sc.x) {
				sc.x = target_d;
			}
		} else if (src.vel_rate.w > 0.0) {
			sc.x = sc.x + src.vel_rate.w * dt * falloff;
		}
		if (params.pack.z != 0u && src.temp_fuel.y > 0.0) {
			sc.z = sc.z + src.temp_fuel.y * dt * falloff;
		}
		if (src.temp_fuel.x > 0.0) {
			let target_t = src.temp_fuel.x * falloff;
			if (target_t > sc.y) {
				if (src.temp_fuel.w > 0.5) {
					sc.y = target_t;
				} else {
					sc.y = sc.y + heat_alpha * (target_t - sc.y);
				}
			}
		}
		v = v + src.vel_rate.xyz * (vel_alpha * falloff);
	}

	// Density and temperature buoyancy along +Y.
	v.y = v.y + (params.forces.x * sc.x + params.forces.y * sc.y) * dt;

	// Closed boundary zero normal component at domain walls.
	if (params.dims.w == 0u) {
		if (gid.x == 0u && v.x < 0.0) { v.x = 0.0; }
		if (gid.x == nx - 1u && v.x > 0.0) { v.x = 0.0; }
		if (gid.y == 0u && v.y < 0.0) { v.y = 0.0; }
		if (gid.y == ny - 1u && v.y > 0.0) { v.y = 0.0; }
		if (gid.z == 0u && v.z < 0.0) { v.z = 0.0; }
		if (gid.z == nz - 1u && v.z > 0.0) { v.z = 0.0; }
	}

	vel_out[idx] = vec4<f32>(v, 0.0);
	scalar_in[idx] = sc;
}
`

const gpuDomainDivergenceWGSL = `@compute @workgroup_size(4, 4, 4)
fn divergence_pass(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let closed = params.dims.w == 0u;

	var vx_l = 0.0;
	if (gid.x > 0u) { vx_l = vel_out[cell_idx(gid.x - 1u, gid.y, gid.z)].x; } else if (!closed) { vx_l = vel_out[idx].x; }
	var vx_r = 0.0;
	if (gid.x + 1u < nx) { vx_r = vel_out[cell_idx(gid.x + 1u, gid.y, gid.z)].x; } else if (!closed) { vx_r = vel_out[idx].x; }

	var vy_d = 0.0;
	if (gid.y > 0u) { vy_d = vel_out[cell_idx(gid.x, gid.y - 1u, gid.z)].y; } else if (!closed) { vy_d = vel_out[idx].y; }
	var vy_u = 0.0;
	if (gid.y + 1u < ny) { vy_u = vel_out[cell_idx(gid.x, gid.y + 1u, gid.z)].y; } else if (!closed) { vy_u = vel_out[idx].y; }

	var vz_b = 0.0;
	if (gid.z > 0u) { vz_b = vel_out[cell_idx(gid.x, gid.y, gid.z - 1u)].z; } else if (!closed) { vz_b = vel_out[idx].z; }
	var vz_f = 0.0;
	if (gid.z + 1u < nz) { vz_f = vel_out[cell_idx(gid.x, gid.y, gid.z + 1u)].z; } else if (!closed) { vz_f = vel_out[idx].z; }

	let div = 0.5 * ((vx_r - vx_l) * params.inv_h.x + (vy_u - vy_d) * params.inv_h.y + (vz_f - vz_b) * params.inv_h.z);
	div_buf[idx] = div;
	press_in[idx] = 0.0;
	press_out[idx] = 0.0;
}
`

const gpuDomainJacobiWGSL = `@compute @workgroup_size(4, 4, 4)
fn jacobi_pressure(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let ax = params.inv_h.x * params.inv_h.x;
	let ay = params.inv_h.y * params.inv_h.y;
	let az = params.inv_h.z * params.inv_h.z;
	let closed = params.dims.w == 0u;

	var sum = -div_buf[idx];
	var diag = 0.0;

	if (gid.x > 0u) {
		sum = sum + ax * press_in[cell_idx(gid.x - 1u, gid.y, gid.z)];
		diag = diag + ax;
	} else if (!closed) {
		diag = diag + ax;
	}
	if (gid.x + 1u < nx) {
		sum = sum + ax * press_in[cell_idx(gid.x + 1u, gid.y, gid.z)];
		diag = diag + ax;
	} else if (!closed) {
		diag = diag + ax;
	}

	if (gid.y > 0u) {
		sum = sum + ay * press_in[cell_idx(gid.x, gid.y - 1u, gid.z)];
		diag = diag + ay;
	} else if (!closed) {
		diag = diag + ay;
	}
	if (gid.y + 1u < ny) {
		sum = sum + ay * press_in[cell_idx(gid.x, gid.y + 1u, gid.z)];
		diag = diag + ay;
	} else if (!closed) {
		diag = diag + ay;
	}

	if (gid.z > 0u) {
		sum = sum + az * press_in[cell_idx(gid.x, gid.y, gid.z - 1u)];
		diag = diag + az;
	} else if (!closed) {
		diag = diag + az;
	}
	if (gid.z + 1u < nz) {
		sum = sum + az * press_in[cell_idx(gid.x, gid.y, gid.z + 1u)];
		diag = diag + az;
	} else if (!closed) {
		diag = diag + az;
	}

	if (diag > 0.0) {
		press_out[idx] = sum / diag;
	} else {
		press_out[idx] = 0.0;
	}
}
`

const gpuDomainProjectWGSL = `@compute @workgroup_size(4, 4, 4)
fn project_velocity(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let closed = params.dims.w == 0u;
	let p_c = press_in[idx];

	var px_l = 0.0;
	if (gid.x > 0u) { px_l = press_in[cell_idx(gid.x - 1u, gid.y, gid.z)]; } else if (closed) { px_l = p_c; }
	var px_r = 0.0;
	if (gid.x + 1u < nx) { px_r = press_in[cell_idx(gid.x + 1u, gid.y, gid.z)]; } else if (closed) { px_r = p_c; }

	var py_d = 0.0;
	if (gid.y > 0u) { py_d = press_in[cell_idx(gid.x, gid.y - 1u, gid.z)]; } else if (closed) { py_d = p_c; }
	var py_u = 0.0;
	if (gid.y + 1u < ny) { py_u = press_in[cell_idx(gid.x, gid.y + 1u, gid.z)]; } else if (closed) { py_u = p_c; }

	var pz_b = 0.0;
	if (gid.z > 0u) { pz_b = press_in[cell_idx(gid.x, gid.y, gid.z - 1u)]; } else if (closed) { pz_b = p_c; }
	var pz_f = 0.0;
	if (gid.z + 1u < nz) { pz_f = press_in[cell_idx(gid.x, gid.y, gid.z + 1u)]; } else if (closed) { pz_f = p_c; }

	var v = vel_out[idx].xyz;
	v.x = v.x - 0.5 * (px_r - px_l) * params.inv_h.x;
	v.y = v.y - 0.5 * (py_u - py_d) * params.inv_h.y;
	v.z = v.z - 0.5 * (pz_f - pz_b) * params.inv_h.z;

	if (closed) {
		if (gid.x == 0u && v.x < 0.0) { v.x = 0.0; }
		if (gid.x == nx - 1u && v.x > 0.0) { v.x = 0.0; }
		if (gid.y == 0u && v.y < 0.0) { v.y = 0.0; }
		if (gid.y == ny - 1u && v.y > 0.0) { v.y = 0.0; }
		if (gid.z == 0u && v.z < 0.0) { v.z = 0.0; }
		if (gid.z == nz - 1u && v.z > 0.0) { v.z = 0.0; }
	}
	vel_in[idx] = vec4<f32>(v, 0.0);
}
`

const gpuDomainAdvectScalarsWGSL = `@compute @workgroup_size(4, 4, 4)
fn advect_scalars(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let dt = params.size_dt.w;
	let v = vel_in[idx].xyz;
	let bx = f32(gid.x) - v.x * dt * params.inv_h.x;
	let by = f32(gid.y) - v.y * dt * params.inv_h.y;
	let bz = f32(gid.z) - v.z * dt * params.inv_h.z;
	var sc = sample_scalar_in(bx, by, bz);

	if (params.forces.z > 0.0) {
		sc.x = sc.x / (1.0 + params.forces.z * dt);
		if (sc.x < 1e-7) { sc.x = 0.0; }
	}
	if (params.forces.w > 0.0) {
		sc.y = sc.y / (1.0 + params.forces.w * dt);
		if (sc.y < 1e-7) { sc.y = 0.0; }
	}
	if (params.pack.z != 0u) {
		let max_burn = params.fire.x * dt;
		if (sc.z > 0.0 && sc.y >= params.fire.w && max_burn > 0.0) {
			let burnt = min(sc.z, max_burn);
			sc.z = sc.z - burnt;
			if (sc.z < 1e-7) { sc.z = 0.0; }
			sc.x = sc.x + burnt * params.fire.y;
			sc.y = sc.y + burnt * params.fire.z;
			sc.w = clamp(burnt / max_burn, 0.0, 1.0);
		} else {
			sc.w = 0.0;
		}
	}
	scalar_out[idx] = sc;
}
`

const gpuDomainCopyScalarsWGSL = `@compute @workgroup_size(4, 4, 4)
fn copy_scalars(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	scalar_in[idx] = scalar_out[idx];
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
	field: vec4<u32>,           // x = GridField index
}

@group(0) @binding(0) var<uniform> params: FluidParams;
@group(0) @binding(1) var<uniform> wfield: WriteField;
@group(0) @binding(2) var<storage, read> stage: array<f32>;
@group(0) @binding(3) var<storage, read_write> scalar_in: array<vec4<f32>>;
@group(0) @binding(4) var<storage, read_write> vel_in: array<vec4<f32>>;

@compute @workgroup_size(4, 4, 4)
fn write_grid(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x >= nx || gid.y >= ny || gid.z >= nz) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	let f = wfield.field.x;
	let val = stage[f * nx * ny * nz + idx];
	if (f < 4u) {
		var s = scalar_in[idx];
		if (f == 0u) {
			s.x = val;
		} else if (f == 1u) {
			s.y = val;
		} else if (f == 2u) {
			s.z = val;
		} else {
			s.w = val;
		}
		scalar_in[idx] = s;
	} else {
		var v = vel_in[idx];
		if (f == 4u) {
			v.x = val;
		} else if (f == 5u) {
			v.y = val;
		} else {
			v.z = val;
		}
		vel_in[idx] = v;
	}
}
`
