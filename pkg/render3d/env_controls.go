package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// GroundedSkyboxParams configures ground-projected skybox rendering on [SkyboxUniform].
//
// When Radius > 0 and Height > 0, rays pointing into the lower hemisphere (dir.y < 0)
// from a camera above the virtual floor plane y = Center.Y intersect that floor and
// re-project onto the capture dome of radius Radius centered at
// (Center.X, Center.Y + Height, Center.Z), giving parallax-consistent floor perspective
// as the camera moves. Rays above the horizon (or beyond the floor-dome intersection
// seam) intersect the dome sphere directly. A zero Radius disables ground projection
// and falls back to an infinite skybox.
type GroundedSkyboxParams struct {
	// Height is the virtual panorama capture height above the floor plane y = Center.Y.
	Height float32
	// Radius is the skybox dome radius centered at (Center.X, Center.Y + Height, Center.Z).
	// Non-positive values disable ground projection.
	Radius float32
	// Center is the world-space anchor on the virtual floor plane (y = Center.Y).
	Center math3d.Vec3
}

// Enabled reports whether p activates ground-projected skybox rendering (finite positive Height and Radius and finite Center).
func (p GroundedSkyboxParams) Enabled() bool {
	return finite(p.Radius) && p.Radius > 0 && finite(p.Height) && p.Height > 0 && finite3(p.Center)
}

// Validate checks that every field of p is finite and non-negative where required, and that an enabled projection (Radius > 0) has a positive Height. Every error wraps [ErrInvalidCubemap].
func (p GroundedSkyboxParams) Validate() error {
	if !finite(p.Height) || p.Height < 0 {
		return fmt.Errorf("%w: grounded skybox height %v must be finite and non-negative", ErrInvalidCubemap, p.Height)
	}
	if !finite(p.Radius) || p.Radius < 0 {
		return fmt.Errorf("%w: grounded skybox radius %v must be finite and non-negative", ErrInvalidCubemap, p.Radius)
	}
	if !finite3(p.Center) {
		return fmt.Errorf("%w: grounded skybox center must be finite", ErrInvalidCubemap)
	}
	if p.Radius > 0 && p.Height <= 0 {
		return fmt.Errorf("%w: grounded skybox height %v must be positive when radius %v is positive", ErrInvalidCubemap, p.Height, p.Radius)
	}
	return nil
}

// Sanitize returns a finite, GPU-safe copy of p, returning the disabled zero value when p is not [GroundedSkyboxParams.Enabled].
func (p GroundedSkyboxParams) Sanitize() GroundedSkyboxParams {
	if !p.Enabled() {
		return GroundedSkyboxParams{}
	}
	return p
}

// ProjectGroundedSkyboxDirection evaluates the exact CPU reference for the ground-projected
// skybox direction transform in [SkyboxWGSL]: given a world-space ray starting at origin in
// direction dir, it returns the unit cubemap lookup direction (before environment rotation).
// When params is disabled or inputs are degenerate, it returns the normalized dir without NaN.
func ProjectGroundedSkyboxDirection(origin, dir math3d.Vec3, params GroundedSkyboxParams) math3d.Vec3 {
	if !finite3(dir) {
		return math3d.Vec3Zero()
	}
	d := dir.Norm()
	if d.LenSq() == 0 || !finite3(d) {
		return math3d.Vec3Zero()
	}
	g := params.Sanitize()
	if !g.Enabled() || !finite3(origin) {
		return d
	}
	h := float64(g.Height)
	radius := float64(g.Radius)
	px := float64(origin.X) - float64(g.Center.X)
	py := float64(origin.Y) - (float64(g.Center.Y) + h)
	pz := float64(origin.Z) - float64(g.Center.Z)
	dx, dy, dz := float64(d.X), float64(d.Y), float64(d.Z)

	b := px*dx + py*dy + pz*dz
	c := px*px + py*py + pz*pz - radius*radius
	disc := b*b - c

	hasT := false
	t := 0.0
	if disc >= 0 {
		tSphere := -b + math.Sqrt(disc)
		if tSphere > 0 {
			t = tSphere
			hasT = true
		}
	}
	if dy < -1e-6 && py > -h {
		tPlane := (-h - py) / dy
		if tPlane > 0 && (!hasT || tPlane < t) {
			t = tPlane
			hasT = true
		}
	}
	if !hasT {
		return d
	}
	sx := px + dx*t
	sy := py + dy*t
	sz := pz + dz*t
	l2 := sx*sx + sy*sy + sz*sz
	if l2 < 1e-12 || math.IsNaN(l2) || math.IsInf(l2, 0) {
		return d
	}
	inv := 1.0 / math.Sqrt(l2)
	return math3d.Vec3{
		X: float32(sx * inv),
		Y: float32(sy * inv),
		Z: float32(sz * inv),
	}
}

// Rotate returns sh rotated in world space by quaternion q using exact L0, L1, and L2
// real spherical-harmonic Wigner-D rotation matrices matching the basis ordering and sign
// conventions of [ComputeIrradianceSH], [ComputeIrradianceSHHDR], and [IrradianceSH.Evaluate].
//
// For any unit normal n, sh.Rotate(q).Evaluate(n) equals sh.Evaluate(q.Inverse().RotateVec3(n))
// within floating-point tolerance, matching [ComputeIrradianceSHHDR] of a cubemap rotated by q.
// Non-unit quaternions are normalized; zero or non-finite quaternions are treated as identity.
func (sh IrradianceSH) Rotate(q math3d.Quat) IrradianceSH {
	qn := sanitizeEnvRotationQuat(q)
	if isIdentityQuat(qn) {
		return sh
	}

	// Build exact float64 3x3 rotation matrix R such that R * v = qn.RotateVec3(v).
	qx, qy, qz, qw := float64(qn.X), float64(qn.Y), float64(qn.Z), float64(qn.W)
	xx, yy, zz := qx*qx, qy*qy, qz*qz
	xy, xz, yz := qx*qy, qx*qz, qy*qz
	wx, wy, wz := qw*qx, qw*qy, qw*qz

	r00 := 1 - 2*(yy+zz)
	r01 := 2 * (xy - wz)
	r02 := 2 * (xz + wy)
	r10 := 2 * (xy + wz)
	r11 := 1 - 2*(xx+zz)
	r12 := 2 * (yz - wx)
	r20 := 2 * (xz - wy)
	r21 := 2 * (yz + wx)
	r22 := 1 - 2*(xx+yy)

	var out IrradianceSH
	// L = 0 (m = 0): rotation-invariant DC band.
	out.Coeff[0] = sh.Coeff[0]

	// L = 1 basis order: [1]=y, [2]=z, [3]=x.
	// Y^(1)(R*v) = D^(1)(R) * Y^(1)(v) -> rows correspond to (y, z, x) of R*v.
	for ch := range 3 {
		cy := float64(sh.Coeff[1][ch])
		cz := float64(sh.Coeff[2][ch])
		cx := float64(sh.Coeff[3][ch])
		out.Coeff[1][ch] = float32(r11*cy + r12*cz + r10*cx)
		out.Coeff[2][ch] = float32(r21*cy + r22*cz + r20*cx)
		out.Coeff[3][ch] = float32(r01*cy + r02*cz + r00*cx)
	}

	// L = 2 basis order: [4]=xy, [5]=yz, [6]=3z^2-1, [7]=xz, [8]=x^2-y^2
	// normalized by C2 so P(u) = [x*y, y*z, (3*z^2 - 1)/(2*sqrt(3)), x*z, (x^2 - y^2)/2].
	// Evaluating P(R*n_k) on five canonical unit vectors yields the exact 5x5 orthogonal
	// Wigner-D matrix D^(2)(R) satisfying Y^(2)(R*v) = D^(2)(R) * Y^(2)(v).
	const invSqrt2 = math.Sqrt2 / 2.0
	const sqrt3 = 1.7320508075688772
	const inv2Sqrt3 = 1.0 / (2.0 * sqrt3)

	evalP := func(vx, vy, vz float64) [5]float64 {
		x := r00*vx + r01*vy + r02*vz
		y := r10*vx + r11*vy + r12*vz
		z := r20*vx + r21*vy + r22*vz
		return [5]float64{
			x * y,
			y * z,
			(3.0*z*z - 1.0) * inv2Sqrt3,
			x * z,
			0.5 * (x*x - y*y),
		}
	}

	p0 := evalP(1, 0, 0)
	p1 := evalP(0, 0, 1)
	p2 := evalP(invSqrt2, invSqrt2, 0)
	p3 := evalP(invSqrt2, 0, invSqrt2)
	p4 := evalP(0, invSqrt2, invSqrt2)

	var d2 [5][5]float64 // d2[row][col]
	for row := range 5 {
		d2[row][0] = 2.0*p2[row] + p1[row]
		d2[row][1] = 2.0*p4[row] + p0[row]
		d2[row][2] = sqrt3 * p1[row]
		d2[row][3] = 2.0*p3[row] - p0[row] - p1[row]
		d2[row][4] = 2.0*p0[row] + p1[row]
	}

	for ch := range 3 {
		c0 := float64(sh.Coeff[4][ch])
		c1 := float64(sh.Coeff[5][ch])
		c2 := float64(sh.Coeff[6][ch])
		c3 := float64(sh.Coeff[7][ch])
		c4 := float64(sh.Coeff[8][ch])
		for row := range 5 {
			out.Coeff[4+row][ch] = float32(
				d2[row][0]*c0 + d2[row][1]*c1 + d2[row][2]*c2 + d2[row][3]*c3 + d2[row][4]*c4,
			)
		}
	}
	return out
}

// sanitizeEnvRotationQuat normalizes q in float64, returning identity for zero or non-finite inputs.
func sanitizeEnvRotationQuat(q math3d.Quat) math3d.Quat {
	if !finite(q.X) || !finite(q.Y) || !finite(q.Z) || !finite(q.W) {
		return math3d.QuatIdentity()
	}
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	l2 := x*x + y*y + z*z + w*w
	if l2 <= 1e-12 {
		return math3d.QuatIdentity()
	}
	inv := 1.0 / math.Sqrt(l2)
	return math3d.Quat{
		X: float32(x * inv),
		Y: float32(y * inv),
		Z: float32(z * inv),
		W: float32(w * inv),
	}
}

func isIdentityQuat(q math3d.Quat) bool {
	return q.X == 0 && q.Y == 0 && q.Z == 0 && (q.W == 1 || q.W == -1)
}

func isIdentityOrZeroQuat(q math3d.Quat) bool {
	return (q.X == 0 && q.Y == 0 && q.Z == 0) && (q.W == 0 || q.W == 1 || q.W == -1)
}

// envInvRotationRows returns the 3 rows of R^-1 = R^T for the world-space rotation q,
// so transforming a world direction d into the unrotated environment space is dot(row[i], d).
func envInvRotationRows(q math3d.Quat) [3][3]float32 {
	qn := sanitizeEnvRotationQuat(q)
	if isIdentityQuat(qn) {
		return [3][3]float32{
			{1, 0, 0},
			{0, 1, 0},
			{0, 0, 1},
		}
	}
	// Rows of R^T are columns of R.
	qx, qy, qz, qw := float64(qn.X), float64(qn.Y), float64(qn.Z), float64(qn.W)
	xx, yy, zz := qx*qx, qy*qy, qz*qz
	xy, xz, yz := qx*qy, qx*qz, qy*qz
	wx, wy, wz := qw*qx, qw*qy, qw*qz

	r00 := float32(1 - 2*(yy+zz))
	r01 := float32(2 * (xy - wz))
	r02 := float32(2 * (xz + wy))
	r10 := float32(2 * (xy + wz))
	r11 := float32(1 - 2*(xx+zz))
	r12 := float32(2 * (yz - wx))
	r20 := float32(2 * (xz - wy))
	r21 := float32(2 * (yz + wx))
	r22 := float32(1 - 2*(xx+yy))

	return [3][3]float32{
		{r00, r10, r20},
		{r01, r11, r21},
		{r02, r12, r22},
	}
}

// camPosFromViewMatrix recovers the camera world position from a rigid view matrix.
func camPosFromViewMatrix(view math3d.Mat4) math3d.Vec3 {
	tx, ty, tz := view[12], view[13], view[14]
	return math3d.Vec3{
		X: -(view[0]*tx + view[1]*ty + view[2]*tz),
		Y: -(view[4]*tx + view[5]*ty + view[6]*tz),
		Z: -(view[8]*tx + view[9]*ty + view[10]*tz),
	}
}

// detectSkyboxOrthoFlag reports 0 for perspective projections, +1 for standard-Z
// orthographic projections, and -1 for reversed-Z orthographic projections.
func detectSkyboxOrthoFlag(proj math3d.Mat4) float32 {
	if math.Abs(float64(proj[11])) < 1e-6 && math.Abs(float64(proj[15]-1)) < 1e-4 {
		if proj[10] > 0 {
			return -1
		}
		return 1
	}
	return 0
}

// EffectiveLOD resolves the mip LOD encoded by [SkyboxUniform]: when BackgroundBlurriness > 0
// and MaxLOD > 0, it maps blurriness in [0, 1] linearly across [0, MaxLOD] and returns the
// maximum of that value and LOD.
func (u SkyboxUniform) EffectiveLOD() float32 {
	lod := max(finiteOrZero(u.LOD), 0)
	blur := float32(clamp64(float64(finiteOrZero(u.BackgroundBlurriness)), 0, 1))
	maxLOD := max(finiteOrZero(u.MaxLOD), 0)
	if blur > 0 && maxLOD > 0 {
		if bLOD := blur * maxLOD; bLOD > lod {
			lod = bLOD
		}
	}
	return lod
}

// skyboxParamsWGSL declares the uniform block shared by [SkyboxWGSL], [SkyboxToneMapWGSL],
// [EquirectangularSkyboxWGSL], and [EquirectangularSkyboxToneMapWGSL].
const skyboxParamsWGSL = `struct SkyboxParams {
	inv_view_proj: mat4x4<f32>,
	exposure: f32,
	lod: f32,
	bg_intensity: f32,
	ortho_flag: f32,
	inv_rot0: vec4<f32>,
	inv_rot1: vec4<f32>,
	inv_rot2: vec4<f32>,
	cam_pos: vec4<f32>,
	ground_center: vec4<f32>,
}

`

// skyboxHelpersWGSL declares ground-projection and environment-rotation helpers shared by all render3d skybox shaders.
const skyboxHelpersWGSL = `fn skybox_project_grounded(origin: vec3<f32>, dir: vec3<f32>, center: vec3<f32>, height: f32, radius: f32) -> vec3<f32> {
	if (radius <= 0.0) {
		return dir;
	}
	let h = max(height, 0.0);
	let dome_center = vec3<f32>(center.x, center.y + h, center.z);
	let p = origin - dome_center;
	let b = dot(p, dir);
	let c = dot(p, p) - radius * radius;
	let disc = b * b - c;

	var has_t = false;
	var t = 0.0;
	if (disc >= 0.0) {
		let t_sphere = -b + sqrt(disc);
		if (t_sphere > 0.0) {
			t = t_sphere;
			has_t = true;
		}
	}
	if (dir.y < -1e-6 && p.y > -h) {
		let t_plane = (-h - p.y) / dir.y;
		if (t_plane > 0.0 && (!has_t || t_plane < t)) {
			t = t_plane;
			has_t = true;
		}
	}
	if (!has_t) {
		return dir;
	}
	let sample_vec = p + dir * t;
	if (dot(sample_vec, sample_vec) < 1e-12) {
		return dir;
	}
	return normalize(sample_vec);
}

fn skybox_rotate_dir(d: vec3<f32>) -> vec3<f32> {
	let r = vec3<f32>(
		dot(skybox.inv_rot0.xyz, d),
		dot(skybox.inv_rot1.xyz, d),
		dot(skybox.inv_rot2.xyz, d),
	);
	if (dot(r, r) < 1e-12) {
		return d;
	}
	return r;
}

`

const skyboxVertexStageWGSL = `struct SkyboxVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) dir: vec3<f32>,
	@location(1) origin: vec3<f32>,
}

@vertex
fn vs_skybox(@builtin(vertex_index) vid: u32) -> SkyboxVertexOut {
	var ndc = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		ndc = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		ndc = vec2<f32>(-1.0, 3.0);
	}
	var out: SkyboxVertexOut;
	out.pos = vec4<f32>(ndc, 1.0, 1.0);
	if (skybox.ortho_flag > 0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p0;
		out.dir = p1 - p0;
	} else if (skybox.ortho_flag < -0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p1;
		out.dir = p0 - p1;
	} else {
		let world = skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0);
		out.origin = skybox.cam_pos.xyz;
		out.dir = world.xyz;
	}
	return out;
}
`
