package particles

// The compute modules behind [GPUEmitter3D]: clear_particles zeroes every slot, simulate ages and integrates live slots, spawn scatters the particles the CPU emitted into their slots, sort_keys and sort_step order the slots back to front for alpha-blended effects, compact_init and compact_step run a ping-pong prefix sum over alive flags for additive effects, and pack compacts live particles into [0, liveCount) of the instance buffer, zeroes trailing slots, and writes the 20-byte DrawIndexedIndirect arguments ({6, liveCount, 0, 0, 0}) on the GPU with no CPU readback. Their arithmetic mirrors Emitter3D.step and Emitter3D.AppendInstances operation for operation, so the two simulators agree within float rounding.
//
// Additive alive-list compaction uses a log2(N) Hillis-Steele prefix sum instead of atomicAdd because NSGo's WGSL compiler does not yet support atomic<u32> or atomic* built-ins in compute shaders (https://github.com/nsgo-dev/nsgo/issues/3389). Once compute atomics land, compact_init/compact_step can be replaced by a single-pass atomic append.
//
// Each entry point is its own module, gpuSimCommonWGSL followed by the entry, because NSGo's WGSL compiler lowers only a module's first @compute entry point (nsgo v0.4.1, internal/shader/wgsl/pipeline.go), so a pipeline naming any later entry runs the first.

// gpuSimCommonWGSL declares the bindings and helpers every entry point shares.
const gpuSimCommonWGSL = `struct Params {
	step: vec4<f32>,
	sim: vec4<f32>,
	counts: vec4<u32>,
	flags: vec4<u32>,
	curve_off: vec4<u32>,
	curve_len: vec4<u32>,
	base_color: vec4<f32>,
	cam_right: vec4<f32>,
	cam_up: vec4<f32>,
	cam_back: vec4<f32>,
	cyl_right: vec4<f32>,
	cyl_up: vec4<f32>,
	rot_x: vec4<f32>,
	rot_y: vec4<f32>,
	rot_z: vec4<f32>,
	origin: vec4<f32>,
	sort: vec4<u32>,
	cam_pos: vec4<f32>,
	cam_fwd: vec4<f32>,
	curve_max_off: vec4<u32>,
	curve_max_len: vec4<u32>,
}

struct Particle {
	pos_age: vec4<f32>,
	vel_life: vec4<f32>,
	attrs: vec4<f32>,
	scale_curve: vec4<f32>,
	tint: vec4<f32>,
}

struct Spawn {
	pos_age: vec4<f32>,
	vel_life: vec4<f32>,
	attrs: vec4<f32>,
	scale_curve: vec4<f32>,
	tint: vec4<f32>,
	slot: vec4<u32>,
}

@group(0) @binding(0) var<uniform> params: Params;
@group(0) @binding(1) var<storage, read_write> particles: array<Particle>;
@group(0) @binding(2) var<storage, read_write> instances: array<u32>;
@group(0) @binding(3) var<storage, read> spawns: array<Spawn>;
@group(0) @binding(4) var<storage, read> stops: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read_write> keys: array<u32>;
@group(0) @binding(6) var<storage, read_write> indirect: array<u32>;

fn clamp01(v: f32) -> f32 {
	if (!(v > 0.0)) {
		return 0.0;
	}
	if (v >= 1.0) {
		return 1.0;
	}
	return v;
}

fn clamp_byte(v: f32) -> f32 {
	if (v <= 0.0) {
		return 0.0;
	}
	if (v >= 255.0) {
		return 255.0;
	}
	return floor(v + 0.5);
}

fn apply_ease(ease: f32, u: f32) -> f32 {
	if (ease < 0.5) {
		return u;
	}
	if (ease < 1.5) {
		if (u >= 1.0) {
			return 1.0;
		}
		return 0.0;
	}
	if (ease < 2.5) {
		return u * u * (3.0 - 2.0 * u);
	}
	if (ease < 3.5) {
		return u * u;
	}
	if (ease < 4.5) {
		let inv = 1.0 - u;
		return 1.0 - inv * inv;
	}
	return u;
}

fn float_curve(off: u32, n: u32, t: f32) -> f32 {
	let first = stops[off * 2u];
	if (n == 1u || t <= first.x) {
		return first.y;
	}
	let last = stops[(off + n - 1u) * 2u];
	if (t >= last.x) {
		return last.y;
	}
	for (var i = 1u; i < n; i = i + 1u) {
		let b = stops[(off + i) * 2u];
		if (t <= b.x) {
			let a = stops[(off + i - 1u) * 2u];
			let span = b.x - a.x;
			if (span <= 0.0) {
				return b.y;
			}
			var f = (t - a.x) / span;
			if (a.z > 0.5) {
				f = apply_ease(a.z, f);
			}
			return a.y + (b.y - a.y) * f;
		}
	}
	return last.y;
}

fn color_curve(off: u32, n: u32, t: f32) -> vec4<f32> {
	let first_t = stops[off * 2u].x;
	if (n == 1u || t <= first_t) {
		return stops[off * 2u + 1u];
	}
	let last = off + n - 1u;
	if (t >= stops[last * 2u].x) {
		return stops[last * 2u + 1u];
	}
	for (var i = 1u; i < n; i = i + 1u) {
		let bt = stops[(off + i) * 2u].x;
		if (t <= bt) {
			let a_meta = stops[(off + i - 1u) * 2u];
			let b = stops[(off + i) * 2u + 1u];
			let span = bt - a_meta.x;
			if (span <= 0.0) {
				return b;
			}
			let a = stops[(off + i - 1u) * 2u + 1u];
			var f = (t - a_meta.x) / span;
			if (a_meta.z > 0.5) {
				f = apply_ease(a_meta.z, f);
			}
			return vec4<f32>(
				clamp_byte(a.x + (b.x - a.x) * f),
				clamp_byte(a.y + (b.y - a.y) * f),
				clamp_byte(a.z + (b.z - a.z) * f),
				clamp_byte(a.w + (b.w - a.w) * f),
			);
		}
	}
	return stops[last * 2u + 1u];
}

fn srgb_to_linear(v: f32) -> f32 {
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn desaturate_red(c: vec4<f32>) -> vec4<f32> {
	if (c.x == 0.0 || c.x < 4.0 * (c.y + c.z)) {
		return c;
	}
	let y = 0.2126 * srgb_to_linear(c.x / 255.0) + 0.7152 * srgb_to_linear(c.y / 255.0) + 0.0722 * srgb_to_linear(c.z / 255.0);
	var s = y * 12.92;
	if (y > 0.0031308) {
		s = 1.055 * pow(y, 1.0 / 2.4) - 0.055;
	}
	let v = floor(s * 255.0 + 0.5);
	return vec4<f32>(v, v, v, c.w);
}

fn rotate_local(v: vec3<f32>) -> vec3<f32> {
	return params.rot_x.xyz * v.x + params.rot_y.xyz * v.y + params.rot_z.xyz * v.z;
}

fn world_pos(p: Particle) -> vec3<f32> {
	var pos = p.pos_age.xyz;
	if (params.flags.x != 0u) {
		if (params.flags.y != 0u) {
			pos = rotate_local(pos);
		}
		pos = pos + params.origin.xyz;
	}
	return pos;
}
`

const gpuSimClearWGSL = `@compute @workgroup_size(64)
fn clear_particles(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= params.counts.x) {
		return;
	}
	var p: Particle;
	p.pos_age = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	p.vel_life = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	p.attrs = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	p.scale_curve = vec4<f32>(1.0, 1.0, 0.0, 0.0);
	p.tint = vec4<f32>(255.0, 255.0, 255.0, 255.0);
	particles[i] = p;
}
`

const gpuSimStepWGSL = `@compute @workgroup_size(64)
fn simulate(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= params.counts.x) {
		return;
	}
	var p = particles[i];
	let life = p.vel_life.w;
	if (life <= 0.0) {
		return;
	}
	let dt = params.step.w;
	let a = p.pos_age.w + dt;
	if (a >= life) {
		p.vel_life = vec4<f32>(p.vel_life.xyz, 0.0);
		particles[i] = p;
		return;
	}
	let v = (p.vel_life.xyz + params.step.xyz) * params.sim.x;
	let pos = p.pos_age.xyz + v * dt;
	p.pos_age = vec4<f32>(pos, a);
	p.vel_life = vec4<f32>(v, life);
	particles[i] = p;
}
`

const gpuSimSpawnWGSL = `@compute @workgroup_size(64)
fn spawn(@builtin(global_invocation_id) gid: vec3<u32>) {
	let k = gid.x;
	if (k >= params.counts.z) {
		return;
	}
	let s = spawns[params.counts.y + k];
	let slot = s.slot.x;
	if (slot >= params.counts.x) {
		return;
	}
	var p: Particle;
	p.pos_age = s.pos_age;
	p.vel_life = s.vel_life;
	p.attrs = s.attrs;
	p.scale_curve = s.scale_curve;
	p.tint = s.tint;
	particles[slot] = p;
}
`

// gpuSimSortKeysWGSL writes one (key, slot) pair per entry of the padded sort range: live slots key on their depth along the camera's forward axis so that ascending keys run back to front, as Emitter3D.SortByDepth's float32SortKeyDesc does, and dead slots and padding take the largest key so they sort last.
//
// It complements bits with an XOR against all ones rather than the ~ operator, because NSGo's software renderer does not evaluate ~ (shaderir.ComplementOp falls through the unary switch in internal/driver/gpu_software.go and yields zero, nsgo v0.4.1), which would key every live particle 0 under nsgotest.
const gpuSimSortKeysWGSL = `fn depth_key_desc(d: f32) -> u32 {
	if (d != d) {
		return 0xffffffffu;
	}
	var u = bitcast<u32>(d);
	if ((u >> 31u) != 0u) {
		u = u ^ 0xffffffffu;
	} else {
		u = u ^ 0x80000000u;
	}
	return u ^ 0xffffffffu;
}

@compute @workgroup_size(64)
fn sort_keys(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= params.sort.x) {
		return;
	}
	var key = 0xffffffffu;
	if (i < params.counts.x) {
		let p = particles[i];
		if (p.vel_life.w > 0.0) {
			key = depth_key_desc(dot(world_pos(p) - params.cam_pos.xyz, params.cam_fwd.xyz));
		}
	}
	keys[i * 2u] = key;
	keys[i * 2u + 1u] = i;
}
`

// gpuSimCompactInitWGSL writes 1 for each live slot and 0 for each dead slot into the first half of keys so compact_step can run an inclusive prefix sum without compute atomics (https://github.com/nsgo-dev/nsgo/issues/3389).
const gpuSimCompactInitWGSL = `@compute @workgroup_size(64)
fn compact_init(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= params.counts.x) {
		return;
	}
	var alive = 0u;
	if (particles[i].vel_life.w > 0.0) {
		alive = 1u;
	}
	keys[i] = alive;
}
`

// gpuSimCompactStepWGSL runs one Hillis-Steele inclusive prefix-sum pass (distance d) from scan[src..src+n) into scan[dst..dst+n), keeping reads and writes in disjoint halves of the buffer.
const gpuSimCompactStepWGSL = `struct CompactStep {
	v: vec4<u32>,
}

@group(0) @binding(0) var<uniform> compact_stage: CompactStep;
@group(0) @binding(1) var<storage, read_write> scan: array<u32>;

@compute @workgroup_size(64)
fn compact_step(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	let n = compact_stage.v.x;
	if (i >= n) {
		return;
	}
	let d = compact_stage.v.y;
	let src = compact_stage.v.z;
	let dst = compact_stage.v.w;
	var sum = scan[src + i];
	if (i >= d) {
		sum = sum + scan[src + i - d];
	}
	scan[dst + i] = sum;
}
`

// gpuSimSortStepWGSL is one compare-and-swap stage (block k, distance j) of a bitonic sort of (key, slot) pairs, ascending by key and then slot, so the order is total and the same on every device. It is a module of its own, with its own bindings, as every stage reads only its (k, j) and the pairs.
const gpuSimSortStepWGSL = `struct SortStep {
	v: vec4<u32>,
}

@group(0) @binding(0) var<uniform> sort_stage: SortStep;
@group(0) @binding(1) var<storage, read_write> pairs: array<vec2<u32>>;

@compute @workgroup_size(64)
fn sort_step(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= sort_stage.v.z) {
		return;
	}
	let l = i ^ sort_stage.v.y;
	if (l <= i) {
		return;
	}
	let a = pairs[i];
	let b = pairs[l];
	let a_after = a.x > b.x || (a.x == b.x && a.y > b.y);
	let ascending = (i & sort_stage.v.x) == 0u;
	if (a_after == ascending) {
		pairs[i] = b;
		pairs[l] = a;
	}
}
`

const gpuSimPackWGSL = `@compute @workgroup_size(64)
fn pack(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	let cap = params.counts.x;
	if (i >= cap) {
		return;
	}
	var slot = i;
	var dst = i;
	if (params.sort.y != 0u) {
		if (i == 0u) {
			var lo = 0u;
			var hi = cap;
			for (var step = 0u; step < 32u; step = step + 1u) {
				if (lo >= hi) {
					break;
				}
				let mid = (lo + hi) >> 1u;
				if (keys[mid * 2u] < 0xffffffffu) {
					lo = mid + 1u;
				} else {
					hi = mid;
				}
			}
			indirect[0] = 6u;
			indirect[1] = lo;
			indirect[2] = 0u;
			indirect[3] = 0u;
			indirect[4] = 0u;
		}
		slot = keys[i * 2u + 1u];
		let p_check = particles[slot];
		if (p_check.vel_life.w <= 0.0) {
			let zero_base = i * 10u;
			for (var k = 0u; k < 10u; k = k + 1u) {
				instances[zero_base + k] = 0u;
			}
			return;
		}
	} else {
		let scan_off = params.sort.z;
		let live_count = keys[scan_off + cap - 1u];
		if (i == 0u) {
			indirect[0] = 6u;
			indirect[1] = live_count;
			indirect[2] = 0u;
			indirect[3] = 0u;
			indirect[4] = 0u;
		}
		if (i >= live_count) {
			let zero_base = i * 10u;
			for (var k = 0u; k < 10u; k = k + 1u) {
				instances[zero_base + k] = 0u;
			}
		}
		let p_check = particles[i];
		if (p_check.vel_life.w <= 0.0) {
			return;
		}
		dst = keys[scan_off + i] - 1u;
	}
	let base = dst * 10u;
	let p = particles[slot];

	let age = p.pos_age.w;
	let t = clamp01(age * p.attrs.w);
	let cf = p.scale_curve.z;
	var sz_mult = 1.0;
	if (params.curve_len.x > 0u) {
		sz_mult = float_curve(params.curve_off.x, params.curve_len.x, t);
	}
	if (params.curve_max_len.x > 0u) {
		let sz_max = float_curve(params.curve_max_off.x, params.curve_max_len.x, t);
		sz_mult = sz_mult + (sz_max - sz_mult) * cf;
	}
	let size = p.attrs.x * sz_mult;
	var al = 1.0;
	if (params.curve_len.y > 0u) {
		al = float_curve(params.curve_off.y, params.curve_len.y, t);
	}
	if (params.curve_max_len.y > 0u) {
		let al_max = float_curve(params.curve_max_off.y, params.curve_max_len.y, t);
		al = al + (al_max - al) * cf;
	}
	var c = params.base_color;
	if (p.scale_curve.w > 1.5) {
		c = p.tint;
	} else {
		if (params.curve_len.w > 0u) {
			c = color_curve(params.curve_off.w, params.curve_len.w, t);
		}
		if (p.scale_curve.w > 0.5) {
			c = vec4<f32>(
				floor((c.x * p.tint.x + 127.0) / 255.0),
				floor((c.y * p.tint.y + 127.0) / 255.0),
				floor((c.z * p.tint.z + 127.0) / 255.0),
				floor((c.w * p.tint.w + 127.0) / 255.0),
			);
		}
	}
	al = al * (c.w / 255.0);
	if (params.flags.z != 0u) {
		c = desaturate_red(c);
		al = min(al, params.sim.y);
	}
	let alpha = clamp01(al);
	var rot = p.attrs.y + p.attrs.z * age;
	if (params.curve_len.z > 0u || params.curve_max_len.z > 0u) {
		var r_lo = 0.0;
		if (params.curve_len.z > 0u) {
			r_lo = float_curve(params.curve_off.z, params.curve_len.z, t);
		}
		if (params.curve_max_len.z > 0u) {
			let r_hi = float_curve(params.curve_max_off.z, params.curve_max_len.z, t);
			rot = rot + r_lo + (r_hi - r_lo) * cf;
		} else {
			rot = rot + r_lo;
		}
	}

	let local = params.flags.x != 0u;
	let local_rot = params.flags.y != 0u;
	let pos = world_pos(p);

	var sz = size;
	if (!(sz > 0.0)) {
		sz = 0.0;
	}
	let sx = sz * p.scale_curve.x;
	let sy = sz * p.scale_curve.y;
	let c_right = params.cam_right.xyz;
	let c_up = params.cam_up.xyz;
	let c_back = params.cam_back.xyz;
	var q_right = c_right * sx;
	var q_up = c_up * sy;
	let mode = params.counts.w;
	if (mode == 1u) {
		q_right = params.cyl_right.xyz * sx;
		q_up = params.cyl_up.xyz * sy;
	} else if (mode == 2u) {
		var v = p.vel_life.xyz;
		if (local && local_rot) {
			v = rotate_local(v);
		}
		let len_sq = v.x * v.x + v.y * v.y + v.z * v.z;
		if (len_sq > 1e-12) {
			let spd = sqrt(len_sq);
			let v_dir = v * (1.0 / spd);
			var side = c_right;
			let cr = cross(v_dir, c_back);
			let cl = cr.x * cr.x + cr.y * cr.y + cr.z * cr.z;
			if (cl > 1e-12) {
				side = cr * (1.0 / sqrt(cl));
			}
			let length = sy + spd * params.sim.z;
			q_right = side * sx;
			q_up = v_dir * length;
		}
	} else if (rot != 0.0) {
		let s = sin(rot);
		let cs = cos(rot);
		q_right = (c_right * cs + c_up * s) * sx;
		q_up = (c_up * cs - c_right * s) * sy;
	}

	instances[base + 0u] = bitcast<u32>(pos.x);
	instances[base + 1u] = bitcast<u32>(pos.y);
	instances[base + 2u] = bitcast<u32>(pos.z);
	instances[base + 3u] = bitcast<u32>(q_right.x);
	instances[base + 4u] = bitcast<u32>(q_right.y);
	instances[base + 5u] = bitcast<u32>(q_right.z);
	instances[base + 6u] = bitcast<u32>(q_up.x);
	instances[base + 7u] = bitcast<u32>(q_up.y);
	instances[base + 8u] = bitcast<u32>(q_up.z);
	let a8 = clamp_byte(alpha * 255.0);
	instances[base + 9u] = u32(c.x) | (u32(c.y) << 8u) | (u32(c.z) << 16u) | (u32(a8) << 24u);
}
`
