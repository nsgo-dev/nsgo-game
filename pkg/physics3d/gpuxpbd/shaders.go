package gpuxpbd

// Each compute pass is compiled with only the bind group declarations required
// by its stage (sim, constraint, or mesh) so every compute pipeline binds at
// most 8 storage buffers (matching WebGPU, D3D11 cs_5_0, and OpenGL 4.3 limits).

const xpbdTypesWGSL = `struct SimParams {
	gravity_h: vec4<f32>,       // xyz = gravity + wind, w = substep dt (h)
	damping_inv: vec4<f32>,     // x = dampFactor, y = invH, z = invHSq, w = damping coefficient
	counts: vec4<u32>,          // x = nParticles, y = nDist, z = nBend, w = nTris
	colliders: vec4<u32>,       // x = nSpheres, y = nPlanes, z = 1 when predict reads drive, w = 0
}

struct BatchParams {
	range: vec4<u32>,           // x = offset, y = count, z = 0, w = 0
}

struct Particle {
	pos_invm: vec4<f32>,        // xyz = pos, w = invMass (0 if pinned)
	prev_rad: vec4<f32>,        // xyz = prevPos, w = radius
	vel_uv: vec4<f32>,          // xyz = vel, w = u
	extra: vec4<f32>,           // x = v, y = friction, z = 0, w = 0
}

struct DistConstraint {
	idx: vec4<u32>,             // x = a, y = b, z = maxOnly (0 or 1), w = 0
	params: vec4<f32>,          // x = restLen, y = compliance, z = 0, w = 0
}

struct BendConstraint {
	idx: vec4<u32>,             // x = a, y = b, z = c, w = d
	params: vec4<f32>,          // x = restAngle, y = compliance, z = 0, w = 0
}

struct ColliderData {
	spheres: array<vec4<f32>, 16>,      // xyz = center, w = radius
	sphere_meta: array<vec4<f32>, 16>,  // x = friction
	planes: array<vec4<f32>, 8>,        // xyz = unit normal, w = offset (dot(n, p) >= offset)
	plane_meta: array<vec4<f32>, 8>,    // x = friction
}

// MeshGrid is a uniform grid over the mesh collider triangles. Each cell lists every triangle whose bounds, grown by the largest particle radius, overlap it, so a particle tests only the cell holding its centre.
struct MeshGrid {
	origin: vec4<f32>,          // xyz = grid minimum corner, w = 0
	inv_cell: vec4<f32>,        // xyz = cells per unit length, w = 0
	dims: vec4<u32>,            // xyz = cell counts, w = triangle count (0 disables)
}

struct MeshTri {
	a: vec4<f32>,               // xyz = vertex A, w = friction
	b: vec4<f32>,               // xyz = vertex B, w = 0
	c: vec4<f32>,               // xyz = vertex C, w = 0
}

struct VertexOut {
	pos_u: vec4<f32>,
	norm_v: vec4<f32>,
}
`

// Stage 1 bindings (predict, collide, update_vel): 2 storage buffers, plus 3 read-only ones in the collide pass's mesh collider group.
// drive holds one vec4 per particle: a free particle's xyz is its own wind acceleration and w its own damping coefficient (0 keeps the shared dampFactor); a pinned particle's xyz is its kinematic target and w the substeps left to reach it.
const xpbdSimBindingsWGSL = xpbdTypesWGSL + `
@group(0) @binding(0) var<uniform> sim: SimParams;
@group(0) @binding(1) var<storage, read_write> particles: array<Particle>;
@group(0) @binding(2) var<uniform> col: ColliderData;
@group(0) @binding(3) var<storage, read_write> drive: array<vec4<f32>>;
`

const xpbdMeshColliderBindingsWGSL = `
@group(1) @binding(0) var<uniform> mgrid: MeshGrid;
@group(1) @binding(1) var<storage, read> mesh_tris: array<MeshTri>;
@group(1) @binding(2) var<storage, read> cell_off: array<u32>;
@group(1) @binding(3) var<storage, read> cell_tris: array<u32>;
`

// Stage 2 bindings (zero_lambda, solve_distance, solve_bending): 5 storage buffers (3 rw, 2 ro).
const xpbdConstraintBindingsWGSL = xpbdTypesWGSL + `
@group(0) @binding(0) var<uniform> sim: SimParams;
@group(0) @binding(1) var<storage, read_write> particles: array<Particle>;
@group(0) @binding(2) var<storage, read> dists: array<DistConstraint>;
@group(0) @binding(3) var<storage, read_write> dist_lambda: array<f32>;
@group(0) @binding(4) var<storage, read> bends: array<BendConstraint>;
@group(0) @binding(5) var<storage, read_write> bend_lambda: array<f32>;
`

// Stage 3 bindings (face_normals_pass, pack_vertices): 6 storage buffers (2 rw, 4 ro).
const xpbdMeshBindingsWGSL = xpbdTypesWGSL + `
@group(0) @binding(0) var<uniform> sim: SimParams;
@group(0) @binding(1) var<storage, read> particles: array<Particle>;
@group(0) @binding(2) var<storage, read_write> vertices: array<VertexOut>;
@group(0) @binding(3) var<storage, read> tris: array<vec4<u32>>;
@group(0) @binding(4) var<storage, read_write> face_normals: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read> vert_off: array<u32>;
@group(0) @binding(6) var<storage, read> vert_tris: array<u32>;
`

const xpbdPredictWGSL = `@compute @workgroup_size(64)
fn predict(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i >= sim.counts.x) {
		return;
	}
	var p = particles[i];
	let pos = p.pos_invm.xyz;
	let w = p.pos_invm.w;
	p.prev_rad = vec4<f32>(pos, p.prev_rad.w);
	if (w <= 0.0) {
		p.vel_uv = vec4<f32>(0.0, 0.0, 0.0, p.vel_uv.w);
		if (sim.colliders.z != 0u) {
			// Kinematic pin: cover the remaining distance to the target in equal parts, landing on it exactly at the last substep.
			let d = drive[i];
			if (d.w >= 1.0) {
				var next = d.xyz;
				if (d.w > 1.0) {
					next = pos + (d.xyz - pos) / d.w;
				}
				p.pos_invm = vec4<f32>(next, w);
				drive[i] = vec4<f32>(d.xyz, d.w - 1.0);
			}
		}
		particles[i] = p;
		return;
	}
	let h = sim.gravity_h.w;
	var accel = sim.gravity_h.xyz;
	var damp = sim.damping_inv.x;
	if (sim.colliders.z != 0u) {
		let d = drive[i];
		accel = accel + d.xyz;
		if (d.w != 0.0) {
			let total = sim.damping_inv.w + d.w;
			damp = 1.0;
			if (total > 0.0) {
				damp = 1.0 / (1.0 + total * h);
			}
		}
	}
	let vel = (p.vel_uv.xyz + accel * h) * damp;
	let next_pos = pos + vel * h;
	p.pos_invm = vec4<f32>(next_pos, w);
	p.vel_uv = vec4<f32>(vel, p.vel_uv.w);
	particles[i] = p;
}
`

const xpbdZeroLambdaWGSL = `@compute @workgroup_size(64)
fn zero_lambda(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i < sim.counts.y) {
		dist_lambda[i] = 0.0;
	}
	if (i < sim.counts.z) {
		bend_lambda[i] = 0.0;
	}
}
`

const xpbdSolveDistWGSL = `@group(1) @binding(0) var<uniform> batch: BatchParams;

@compute @workgroup_size(64)
fn solve_distance(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let k = gid.y * (nwg.x * 64u) + gid.x;
	if (k >= batch.range.y) {
		return;
	}
	let ci = batch.range.x + k;
	let c = dists[ci];
	let a = c.idx.x;
	let b = c.idx.y;
	var pa = particles[a];
	var pb = particles[b];
	let wa = pa.pos_invm.w;
	let wb = pb.pos_invm.w;
	if (wa + wb <= 0.0) {
		return;
	}
	let d = pb.pos_invm.xyz - pa.pos_invm.xyz;
	let dist = length(d);
	if (dist <= 1e-6) {
		return;
	}
	let err = dist - c.params.x;
	if (c.idx.z != 0u && err <= 0.0) {
		return;
	}
	let n = d / dist;
	let alpha_tilde = c.params.y * sim.damping_inv.z;
	let denom = wa + wb + alpha_tilde;
	if (denom <= 1e-12) {
		return;
	}
	let old_lam = dist_lambda[ci];
	var d_lam = (-err - alpha_tilde * old_lam) / denom;
	var new_lam = old_lam + d_lam;
	if (c.idx.z != 0u && new_lam > 0.0) {
		d_lam = -old_lam;
		new_lam = 0.0;
	}
	dist_lambda[ci] = new_lam;
	if (wa > 0.0) {
		pa.pos_invm = vec4<f32>(pa.pos_invm.xyz - n * (d_lam * wa), wa);
		particles[a] = pa;
	}
	if (wb > 0.0) {
		pb.pos_invm = vec4<f32>(pb.pos_invm.xyz + n * (d_lam * wb), wb);
		particles[b] = pb;
	}
}
`

const xpbdSolveBendWGSL = `@group(1) @binding(0) var<uniform> batch: BatchParams;

@compute @workgroup_size(64)
fn solve_bending(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let k = gid.y * (nwg.x * 64u) + gid.x;
	if (k >= batch.range.y) {
		return;
	}
	let ci = batch.range.x + k;
	let c = bends[ci];
	let ia = c.idx.x;
	let ib = c.idx.y;
	let ic = c.idx.z;
	let id = c.idx.w;
	var pa = particles[ia];
	var pb = particles[ib];
	var pc = particles[ic];
	var pd = particles[id];
	let wa = pa.pos_invm.w;
	let wb = pb.pos_invm.w;
	let wc = pc.pos_invm.w;
	let wd = pd.pos_invm.w;
	if (wa + wb + wc + wd <= 0.0) {
		return;
	}
	let pA = pa.pos_invm.xyz;
	let pB = pb.pos_invm.xyz;
	let pC = pc.pos_invm.xyz;
	let pD = pd.pos_invm.xyz;
	let e = pB - pA;
	let e_len_sq = dot(e, e);
	if (e_len_sq <= 1e-10) {
		return;
	}
	let e_len = sqrt(e_len_sq);
	let e1 = pC - pA;
	let e2 = pD - pA;
	let n1 = cross(e, e1);
	let n2 = cross(e2, e);
	let n1_sq = dot(n1, n1);
	let n2_sq = dot(n2, n2);
	if (n1_sq <= 1e-10 || n2_sq <= 1e-10) {
		return;
	}
	let u1 = n1 / sqrt(n1_sq);
	let u2 = n2 / sqrt(n2_sq);
	let e_hat = e / e_len;
	let sin_a = dot(cross(u1, u2), e_hat);
	let cos_a = dot(u1, u2);
	let phi = atan2(sin_a, cos_a);
	var err = phi - c.params.x;
	if (err > 3.14159265) {
		err = err - 6.2831853;
	} else if (err <= -3.14159265) {
		err = err + 6.2831853;
	}
	let gC = n1 * (-e_len / n1_sq);
	let gD = n2 * (-e_len / n2_sq);
	let t1 = dot(e1, e) / e_len_sq;
	let t2 = dot(e2, e) / e_len_sq;
	let gB = gC * (-t1) + gD * (-t2);
	let gA = gC * (t1 - 1.0) + gD * (t2 - 1.0);
	let alpha_tilde = c.params.y * sim.damping_inv.z;
	let denom = wa * dot(gA, gA) + wb * dot(gB, gB) + wc * dot(gC, gC) + wd * dot(gD, gD) + alpha_tilde;
	if (denom <= 1e-10) {
		return;
	}
	let old_lam = bend_lambda[ci];
	let d_lam = (-err - alpha_tilde * old_lam) / denom;
	bend_lambda[ci] = old_lam + d_lam;
	if (wa > 0.0) {
		pa.pos_invm = vec4<f32>(pA + gA * (d_lam * wa), wa);
		particles[ia] = pa;
	}
	if (wb > 0.0) {
		pb.pos_invm = vec4<f32>(pB + gB * (d_lam * wb), wb);
		particles[ib] = pb;
	}
	if (wc > 0.0) {
		pc.pos_invm = vec4<f32>(pC + gC * (d_lam * wc), wc);
		particles[ic] = pc;
	}
	if (wd > 0.0) {
		pd.pos_invm = vec4<f32>(pD + gD * (d_lam * wd), wd);
		particles[id] = pd;
	}
}
`

// closest_point_on_triangle ports physics3d's closestPointOnTriangle (Ericson's Voronoi-region walk) so mesh contacts match SoftWorld's TestSphereTriangle.
const xpbdCollideWGSL = `fn closest_point_on_triangle(p: vec3<f32>, a: vec3<f32>, b: vec3<f32>, c: vec3<f32>) -> vec3<f32> {
	let ab = b - a;
	let ac = c - a;
	let ap = p - a;
	let d1 = dot(ab, ap);
	let d2 = dot(ac, ap);
	if (d1 <= 0.0 && d2 <= 0.0) {
		return a;
	}
	let bp = p - b;
	let d3 = dot(ab, bp);
	let d4 = dot(ac, bp);
	if (d3 >= 0.0 && d4 <= d3) {
		return b;
	}
	let vc = d1 * d4 - d3 * d2;
	if (vc <= 0.0 && d1 >= 0.0 && d3 <= 0.0) {
		return a + ab * (d1 / (d1 - d3));
	}
	let cp = p - c;
	let d5 = dot(ab, cp);
	let d6 = dot(ac, cp);
	if (d6 >= 0.0 && d5 <= d6) {
		return c;
	}
	let vb = d5 * d2 - d1 * d6;
	if (vb <= 0.0 && d2 >= 0.0 && d6 <= 0.0) {
		return a + ac * (d2 / (d2 - d6));
	}
	let va = d3 * d6 - d5 * d4;
	if (va <= 0.0 && (d4 - d3) >= 0.0 && (d5 - d6) >= 0.0) {
		return b + (c - b) * ((d4 - d3) / ((d4 - d3) + (d5 - d6)));
	}
	let denom = 1.0 / (va + vb + vc);
	return a + ab * (vb * denom) + ac * (vc * denom);
}

@compute @workgroup_size(64)
fn collide(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i >= sim.counts.x) {
		return;
	}
	var p = particles[i];
	let w = p.pos_invm.w;
	if (w <= 0.0) {
		return;
	}
	var pos = p.pos_invm.xyz;
	let prev = p.prev_rad.xyz;
	let rad = max(p.prev_rad.w, 1e-4);
	let p_fric = max(p.extra.y, 0.0);

	for (var s = 0u; s < sim.colliders.x; s = s + 1u) {
		let sp = col.spheres[s];
		let delta = pos - sp.xyz;
		let dist = length(delta);
		let min_d = sp.w + rad;
		if (dist < min_d) {
			var n = vec3<f32>(0.0, 1.0, 0.0);
			if (dist > 1e-6) {
				n = delta / dist;
			}
			let depth = min_d - dist;
			pos = pos + n * depth;
			let mu = sqrt(p_fric * max(col.sphere_meta[s].x, 0.0));
			if (mu > 0.0) {
				let disp = pos - prev;
				let tang = disp - n * dot(disp, n);
				let t_len = length(tang);
				if (t_len > 1e-6) {
					let max_slide = mu * depth;
					if (t_len <= max_slide) {
						pos = pos - tang;
					} else {
						pos = pos - tang * (max_slide / t_len);
					}
				}
			}
		}
	}

	for (var pl = 0u; pl < sim.colliders.y; pl = pl + 1u) {
		let plane = col.planes[pl];
		let n = plane.xyz;
		let signed_d = dot(n, pos) - plane.w - rad;
		if (signed_d < 0.0) {
			let depth = -signed_d;
			pos = pos + n * depth;
			let mu = sqrt(p_fric * max(col.plane_meta[pl].x, 0.0));
			if (mu > 0.0) {
				let disp = pos - prev;
				let tang = disp - n * dot(disp, n);
				let t_len = length(tang);
				if (t_len > 1e-6) {
					let max_slide = mu * depth;
					if (t_len <= max_slide) {
						pos = pos - tang;
					} else {
						pos = pos - tang * (max_slide / t_len);
					}
				}
			}
		}
	}

	if (mgrid.dims.w > 0u) {
		let g = (pos - mgrid.origin.xyz) * mgrid.inv_cell.xyz;
		if (all(g >= vec3<f32>(0.0)) && all(g < vec3<f32>(mgrid.dims.xyz))) {
			let c = min(vec3<u32>(g), mgrid.dims.xyz - vec3<u32>(1u));
			let cell = (c.z * mgrid.dims.y + c.y) * mgrid.dims.x + c.x;
			let end = cell_off[cell + 1u];
			for (var k = cell_off[cell]; k < end; k = k + 1u) {
				let tri = mesh_tris[cell_tris[k]];
				let q = closest_point_on_triangle(pos, tri.a.xyz, tri.b.xyz, tri.c.xyz);
				let d = pos - q;
				let dist_sq = dot(d, d);
				if (dist_sq < rad * rad) {
					let dist = sqrt(dist_sq);
					var n = vec3<f32>(0.0, 1.0, 0.0);
					var depth = rad;
					if (dist > 1e-6) {
						n = d / dist;
						depth = rad - dist;
					} else {
						let face = cross(tri.b.xyz - tri.a.xyz, tri.c.xyz - tri.a.xyz);
						let face_len = length(face);
						if (face_len > 0.0) {
							n = face / face_len;
						}
					}
					pos = pos + n * depth;
					let mu = sqrt(p_fric * max(tri.a.w, 0.0));
					if (mu > 0.0) {
						let disp = pos - prev;
						let tang = disp - n * dot(disp, n);
						let t_len = length(tang);
						if (t_len > 1e-6) {
							let max_slide = mu * depth;
							if (t_len <= max_slide) {
								pos = pos - tang;
							} else {
								pos = pos - tang * (max_slide / t_len);
							}
						}
					}
				}
			}
		}
	}

	p.pos_invm = vec4<f32>(pos, w);
	particles[i] = p;
}
`

const xpbdUpdateVelWGSL = `@compute @workgroup_size(64)
fn update_vel(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let i = gid.y * (nwg.x * 64u) + gid.x;
	if (i >= sim.counts.x) {
		return;
	}
	var p = particles[i];
	if (p.pos_invm.w <= 0.0) {
		p.vel_uv = vec4<f32>(0.0, 0.0, 0.0, p.vel_uv.w);
		particles[i] = p;
		return;
	}
	let vel = (p.pos_invm.xyz - p.prev_rad.xyz) * sim.damping_inv.y;
	p.vel_uv = vec4<f32>(vel, p.vel_uv.w);
	particles[i] = p;
}
`

const xpbdFaceNormalsWGSL = `@compute @workgroup_size(64)
fn face_normals_pass(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let t = gid.y * (nwg.x * 64u) + gid.x;
	if (t >= sim.counts.w) {
		return;
	}
	let tri = tris[t];
	let p0 = particles[tri.x].pos_invm.xyz;
	let p1 = particles[tri.y].pos_invm.xyz;
	let p2 = particles[tri.z].pos_invm.xyz;
	let fn_vec = cross(p1 - p0, p2 - p0);
	face_normals[t] = vec4<f32>(fn_vec, 0.0);
}
`

const xpbdPackVerticesWGSL = `@compute @workgroup_size(64)
fn pack_vertices(@builtin(global_invocation_id) gid: vec3<u32>, @builtin(num_workgroups) nwg: vec3<u32>) {
	let v = gid.y * (nwg.x * 64u) + gid.x;
	if (v >= sim.counts.x) {
		return;
	}
	let p = particles[v];
	var norm = vec3<f32>(0.0, 1.0, 0.0);
	if (sim.counts.w > 0u) {
		let start = vert_off[v];
		let end = vert_off[v + 1u];
		var sum = vec3<f32>(0.0, 0.0, 0.0);
		for (var k = start; k < end; k = k + 1u) {
			sum = sum + face_normals[vert_tris[k]].xyz;
		}
		let l = length(sum);
		if (l > 1e-6) {
			norm = sum / l;
		}
	}
	var out: VertexOut;
	out.pos_u = vec4<f32>(p.pos_invm.xyz, p.vel_uv.w);
	out.norm_v = vec4<f32>(norm, p.extra.x);
	vertices[v] = out;
}
`
