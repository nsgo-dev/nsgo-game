package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// DefaultSubsurfaceMaxSteps is the default maximum number of internal volumetric scattering
	// steps per random walk when RandomWalkSubsurfaceOptions.MaxSteps == 0.
	DefaultSubsurfaceMaxSteps = 256
	// MaxSubsurfaceSteps is the largest step cap accepted in RandomWalkSubsurfaceOptions.MaxSteps.
	MaxSubsurfaceSteps = 1024

	maxSubsurfaceAnisotropy  = float32(0.99)
	maxSubsurfaceMFP         = float32(1e15)
	minSubsurfaceWalkStepsRR = 8
	subsurfaceRRThreshold    = float32(0.95)
	subsurfaceRRMinSurvival  = float32(0.05)
)

// RandomWalkSubsurfaceOptions configures opt-in volumetric random-walk subsurface scattering
// inside closed meshes in [RenderCamera].
type RandomWalkSubsurfaceOptions struct {
	// MaxSteps caps the number of internal scattering steps per subsurface walk
	// (default DefaultSubsurfaceMaxSteps, at most MaxSubsurfaceSteps).
	MaxSteps int
	// Anisotropy is the default Henyey-Greenstein phase function asymmetry parameter g in (-1, 1)
	// when a material leaves [Material.SubsurfaceAnisotropy] at 0 (default 0, isotropic).
	// Positive values scatter forward and negative values scatter backward; magnitudes are
	// clamped internally to 0.99 for numerical stability.
	Anisotropy float32
}

// Validate reports whether o holds valid random-walk subsurface scattering settings.
func (o RandomWalkSubsurfaceOptions) Validate() error {
	_, err := o.normalized()
	return err
}

func (o RandomWalkSubsurfaceOptions) normalized() (RandomWalkSubsurfaceOptions, error) {
	if o.MaxSteps < 0 || o.MaxSteps > MaxSubsurfaceSteps {
		return o, fmt.Errorf("lightbake: random-walk subsurface max steps %d must be within 0..%d (0 uses the default)", o.MaxSteps, MaxSubsurfaceSteps)
	}
	if o.MaxSteps == 0 {
		o.MaxSteps = DefaultSubsurfaceMaxSteps
	}
	if !isFinite32(o.Anisotropy) || o.Anisotropy <= -1 || o.Anisotropy >= 1 {
		return o, fmt.Errorf("lightbake: random-walk subsurface anisotropy %v must be finite and in (-1, 1)", o.Anisotropy)
	}
	o.Anisotropy = math3d.Clamp(o.Anisotropy, -maxSubsurfaceAnisotropy, maxSubsurfaceAnisotropy)
	return o, nil
}

// sanitizeSubsurfaceAnisotropy turns non-finite values into 0 and clamps g to [-0.99, 0.99].
func sanitizeSubsurfaceAnisotropy(g float32) float32 {
	if !isFinite32(g) {
		return 0
	}
	return math3d.Clamp(g, -maxSubsurfaceAnisotropy, maxSubsurfaceAnisotropy)
}

// resolveSubsurfaceAnisotropy returns the sanitized Henyey-Greenstein anisotropy g for mat.
func (rt *rayTracer) resolveSubsurfaceAnisotropy(mat *Material) float32 {
	if mat.SubsurfaceAnisotropy != 0 {
		return sanitizeSubsurfaceAnisotropy(mat.SubsurfaceAnisotropy)
	}
	if rt.randomWalkSubsurface != nil {
		return rt.randomWalkSubsurface.Anisotropy
	}
	return 0
}

// materialHasExplicitSubsurfaceRadius reports whether m sets any positive finite channel on SubsurfaceRadius.
func materialHasExplicitSubsurfaceRadius(m *Material) bool {
	return nonNegativeOrZero(m.SubsurfaceRadius.X) > 0 ||
		nonNegativeOrZero(m.SubsurfaceRadius.Y) > 0 ||
		nonNegativeOrZero(m.SubsurfaceRadius.Z) > 0
}

// materialHasRandomWalkSubsurface reports whether m can enter volumetric random-walk subsurface
// scattering when RandomWalkSubsurface is enabled: a non-unlit, closed solid (single-sided)
// with positive Subsurface.Amount and at least one positive mean-free-path channel.
func materialHasRandomWalkSubsurface(m *Material) bool {
	if m.Unlit || !m.closed() || !(unitOrZero(m.Subsurface.Amount) > 0) {
		return false
	}
	if materialHasExplicitSubsurfaceRadius(m) {
		return true
	}
	if !(nonNegativeOrZero(m.Subsurface.Radius) > 0) {
		return false
	}
	c := m.Subsurface.Color
	return nonNegativeOrZero(c[0]) > 0 || nonNegativeOrZero(c[1]) > 0 || nonNegativeOrZero(c[2]) > 0
}

// subsurfaceMFP computes the sanitized per-channel world-space mean free path for a hit.
// Explicit Material.SubsurfaceRadius overrides Subsurface.Radius * Subsurface.Color when positive;
// both respect ThicknessTexture scaling. It reports false when no channel has positive MFP or
// when subsurface contribution is zero.
func subsurfaceMFP(mat *Material, sp *shadingPoint) (math3d.Vec3, bool) {
	if mat.Unlit || !mat.closed() {
		return math3d.Vec3{}, false
	}
	a := unitOrZero(sp.subsurface.Amount)
	k := a * (1 - math3d.Clamp(sp.metallic, 0, 1)) * (1 - math3d.Clamp(sp.transmission, 0, 1))
	if !(k > 0) {
		return math3d.Vec3{}, false
	}
	clampMFP := func(v float64) float32 {
		if !(v > 0) || math.IsNaN(v) {
			return 0
		}
		if v > float64(maxSubsurfaceMFP) {
			return maxSubsurfaceMFP
		}
		return float32(v)
	}
	rx := nonNegativeOrZero(mat.SubsurfaceRadius.X)
	ry := nonNegativeOrZero(mat.SubsurfaceRadius.Y)
	rz := nonNegativeOrZero(mat.SubsurfaceRadius.Z)
	var mfp math3d.Vec3
	if rx > 0 || ry > 0 || rz > 0 {
		ts := float64(nonNegativeOrZero(sp.thicknessScale))
		mfp = math3d.Vec3{
			X: clampMFP(float64(rx) * ts),
			Y: clampMFP(float64(ry) * ts),
			Z: clampMFP(float64(rz) * ts),
		}
	} else {
		r := float64(nonNegativeOrZero(sp.subsurface.Radius))
		if !(r > 0) {
			return math3d.Vec3{}, false
		}
		c := sp.subsurface.Color
		mfp = math3d.Vec3{
			X: clampMFP(r * float64(nonNegativeOrZero(c[0]))),
			Y: clampMFP(r * float64(nonNegativeOrZero(c[1]))),
			Z: clampMFP(r * float64(nonNegativeOrZero(c[2]))),
		}
	}
	if !(mfp.X > 0 || mfp.Y > 0 || mfp.Z > 0) {
		return math3d.Vec3{}, false
	}
	return mfp, true
}

// subsurfaceSingleScatterAlbedo maps a target semi-infinite diffuse reflectance A in [0, 1]
// to the single-scattering albedo alpha in [0, 1] for Henyey-Greenstein anisotropy g in (-1, 1).
//
// For isotropic scattering (g = 0), this is the exact inverse of van de Hulst's (1980)
// bihemispherical reflectance formula R(s) = (1 - s)(1 - 0.139 s) / (1 + 1.170 s) with
// s = sqrt(1 - alpha_iso) (Chiang, Kutz & Burley 2016 / Cycles). For anisotropic scattering,
// the similarity relation alpha = alpha_iso / (1 - g + g * alpha_iso) preserves semi-infinite
// diffuse reflectance across g.
func subsurfaceSingleScatterAlbedo(reflectance, g float32) float32 {
	a := float64(unitOrZero(reflectance))
	if a <= 0 {
		return 0
	}
	if a >= 1 {
		return 1
	}
	disc := 9.59217 + 41.6808*a + 17.7126*a*a
	s := 4.09712 + 4.20863*a - math.Sqrt(math.Max(disc, 0))
	if s <= 0 {
		return 1
	}
	if s >= 1 {
		return 0
	}
	alphaIso := 1 - s*s
	gf := float64(sanitizeSubsurfaceAnisotropy(g))
	if gf == 0 {
		return float32(alphaIso)
	}
	denom := 1 - gf + gf*alphaIso
	if !(denom > 0) {
		return 1
	}
	alpha := alphaIso / denom
	if alpha <= 0 {
		return 0
	}
	if alpha >= 1 {
		return 1
	}
	return float32(alpha)
}

// sampleHenyeyGreenstein draws a unit direction scattered from travel direction dir according
// to the Henyey-Greenstein phase function with asymmetry parameter g in [-0.99, 0.99].
func sampleHenyeyGreenstein(dir math3d.Vec3, g, u1, u2 float32) math3d.Vec3 {
	gf := float64(sanitizeSubsurfaceAnisotropy(g))
	var cosTheta float64
	if math.Abs(gf) < 1e-4 {
		cosTheta = 1 - 2*float64(u1)
	} else {
		sq := (1 - gf*gf) / (1 - gf + 2*gf*float64(u1))
		cosTheta = (1 + gf*gf - sq*sq) / (2 * gf)
	}
	if cosTheta < -1 {
		cosTheta = -1
	} else if cosTheta > 1 {
		cosTheta = 1
	}
	sinTheta := math.Sqrt(math.Max(1-cosTheta*cosTheta, 0))
	phi := 2 * math.Pi * float64(u2)
	sPhi, cPhi := math.Sincos(phi)
	t, b := orthonormalBasis(dir)
	out := t.Scale(float32(sinTheta * cPhi)).Add(b.Scale(float32(sinTheta * sPhi))).Add(dir.Scale(float32(cosTheta)))
	if l := out.Len(); l > 1e-8 && isFinite32(l) {
		return out.Scale(1 / l)
	}
	return dir
}

type subsurfaceExit struct {
	pos, n, fn, geomN math3d.Vec3
	weight            math3d.Vec3
	bias              float32 // see rayBias
	edge              terminator
	ok                bool
}

// walkSubsurface runs a volumetric random walk inside hit's mesh starting with a cosine-weighted
// inward ray at hit.Pos, using balance-heuristic spectral MIS across the RGB extinction channels,
// Henyey-Greenstein phase scattering, Russian roulette, and same-mesh boundary detection.
// On exit it returns the outward boundary point, normals, and unbiased RGB walk throughput.
func (rt *rayTracer) walkSubsurface(hit *Hit, mat *Material, sp *shadingPoint, geomN, n, fn math3d.Vec3, u1, u2 float32, rng *texelRNG) subsurfaceExit {
	mfp, ok := subsurfaceMFP(mat, sp)
	if !ok {
		return subsurfaceExit{}
	}
	target := math3d.Vec3{
		X: unitOrZero(sp.base.X),
		Y: unitOrZero(sp.base.Y),
		Z: unitOrZero(sp.base.Z),
	}
	if target == (math3d.Vec3{}) {
		return subsurfaceExit{}
	}

	posScale := max(float32(1), max(abs32(hit.Pos.X), max(abs32(hit.Pos.Y), abs32(hit.Pos.Z))))
	geoEps := float32(1e-6) * posScale
	minWalkMFP := float32(5) * geoEps
	maxMFP := max(mfp.X, max(mfp.Y, mfp.Z))
	if maxMFP < minWalkMFP {
		// Optically local limit (MFP below geometric precision): exits immediately at the entry point
		// with target diffuse reflectance, avoiding float32 self-intersection or energy loss.
		if geomN.Dot(fn) <= 0 {
			geomN = fn
		}
		return subsurfaceExit{
			pos:    hit.Pos,
			bias:   hit.bias,
			edge:   rt.terminatorAt(hit, rt.triangle(hit.TriIdx), geomN),
			n:      n,
			fn:     fn,
			geomN:  geomN,
			weight: target,
			ok:     true,
		}
	}

	g := rt.resolveSubsurfaceAnisotropy(mat)
	alpha := [3]float64{
		float64(subsurfaceSingleScatterAlbedo(target.X, g)),
		float64(subsurfaceSingleScatterAlbedo(target.Y, g)),
		float64(subsurfaceSingleScatterAlbedo(target.Z, g)),
	}
	// Floor sub-threshold channels to minWalkMFP so channels with 0 or tiny MFP scatter locally
	// at the surface (preserving base albedo on thick solids) while transmitting zero across
	// macroscopic thickness.
	mfpArr := [3]float64{
		float64(max(mfp.X, minWalkMFP)),
		float64(max(mfp.Y, minWalkMFP)),
		float64(max(mfp.Z, minWalkMFP)),
	}
	sigmaT := [3]float64{1 / mfpArr[0], 1 / mfpArr[1], 1 / mfpArr[2]}

	// Cosine-weighted inward entry direction around -fn guarantees the walk starts inside the solid
	// and matches van de Hulst's bihemispherical reflectance R_s(alpha) at every view angle.
	dir := sampleCosineHemisphere(fn.Scale(-1), max(u1, 1e-6), u2)
	if dir.Dot(fn) >= -1e-6 {
		dir = fn.Scale(-1)
	}
	pos := hit.Pos
	matIdx := hit.MatIdx
	entryTri := hit.TriIdx
	var bounds math3d.AABB
	hasBounds := matIdx >= 0 && matIdx < len(rt.meshBounds)
	if hasBounds {
		b := rt.meshBounds[matIdx]
		pad := math3d.Vec3{X: geoEps, Y: geoEps, Z: geoEps}
		bounds = math3d.AABB{Min: b.Min.Sub(pad), Max: b.Max.Add(pad)}
	}

	beta := [3]float64{1, 1, 1}
	maxSteps := DefaultSubsurfaceMaxSteps
	if rt.randomWalkSubsurface != nil && rt.randomWalkSubsurface.MaxSteps > 0 {
		maxSteps = rt.randomWalkSubsurface.MaxSteps
	}

	for step := range maxSteps {
		sumBeta := beta[0] + beta[1] + beta[2]
		if !(sumBeta > 1e-8) || math.IsNaN(sumBeta) || math.IsInf(sumBeta, 0) {
			return subsurfaceExit{}
		}
		p := [3]float64{beta[0] / sumBeta, beta[1] / sumBeta, beta[2] / sumBeta}

		// Pick sampling channel proportional to current throughput so spectral MIS keeps L1 norm bounded.
		uc := float64(rng.float32())
		ch := 2
		if uc < p[0] {
			ch = 0
		} else if uc < p[0]+p[1] {
			ch = 1
		}
		// Guard against picking a zero-probability channel due to rounding.
		if !(p[ch] > 0) {
			if p[0] >= p[1] && p[0] >= p[2] {
				ch = 0
			} else if p[1] >= p[2] {
				ch = 1
			} else {
				ch = 2
			}
		}

		ut := min(max(1-float64(rng.float32()), 1e-7), 1-1e-7)
		tScatter := -math.Log(ut) / sigmaT[ch]
		if !(tScatter > 0) || math.IsNaN(tScatter) || math.IsInf(tScatter, 0) {
			return subsurfaceExit{}
		}
		tMax := float32(tScatter)
		if math.IsInf(float64(tMax), 0) || tMax > math.MaxFloat32*0.5 {
			tMax = math.MaxFloat32 * 0.5
		}

		var tMin float32
		skipTri := -1
		if step == 0 {
			tMin = geoEps
			skipTri = entryTri
		}
		exitHit, backFace, hitBoundary := rt.bvh.intersectMat(Ray{Origin: pos, Dir: dir}, tMin, tMax, matIdx, skipTri, geoEps)
		if hitBoundary {
			if !backFace {
				// Hit a front face of another shell or self-intersecting part within the same mesh
				// rather than exiting the current closed interior: terminate cleanly instead of
				// emitting an inverted-normal exit or crossing air.
				return subsurfaceExit{}
			}
			d := float64(exitHit.T)
			var trans [3]float64
			var denom float64
			for c := range 3 {
				trans[c] = math.Exp(-sigmaT[c] * d)
				denom += p[c] * trans[c]
			}
			if !(denom > 0) || math.IsNaN(denom) || math.IsInf(denom, 0) {
				return subsurfaceExit{}
			}
			weight := math3d.Vec3{
				X: float32(beta[0] * trans[0] / denom),
				Y: float32(beta[1] * trans[1] / denom),
				Z: float32(beta[2] * trans[2] / denom),
			}
			if !isFiniteVec3(weight) || (weight.X <= 0 && weight.Y <= 0 && weight.Z <= 0) {
				return subsurfaceExit{}
			}
			// intersectMat returns the triangle's true outward FaceNormal and Normal directly.
			exitFN := exitHit.FaceNormal
			exitN := exitHit.Normal
			if exitN.Dot(exitFN) <= 0 {
				exitN = exitFN
			}
			outN := exitN
			if mat.BevelRadius > 0 {
				outN = rt.bevelNormal(&exitHit, rt.triangle(exitHit.TriIdx), Ray{Origin: pos, Dir: dir}, exitN)
			}
			return subsurfaceExit{
				pos:    exitHit.Pos,
				bias:   exitHit.bias,
				edge:   rt.terminatorAt(&exitHit, rt.triangle(exitHit.TriIdx), exitN),
				n:      outN,
				fn:     exitFN,
				geomN:  exitN,
				weight: weight,
				ok:     true,
			}
		}

		// No boundary before tScatter: advance to the internal scattering vertex.
		nextPos := pos.Add(dir.Scale(tMax))
		if !isFiniteVec3(nextPos) {
			return subsurfaceExit{}
		}
		if hasBounds && !aabbContains(bounds, nextPos) {
			// A ray inside a closed mesh cannot leave its bounding box without hitting a boundary face;
			// escaping the bounds means the mesh is open/non-closed along this direction.
			return subsurfaceExit{}
		}

		var denom float64
		var num [3]float64
		for c := range 3 {
			tr := math.Exp(-sigmaT[c] * tScatter)
			denom += p[c] * sigmaT[c] * tr
			num[c] = beta[c] * alpha[c] * sigmaT[c] * tr
		}
		if !(denom > 0) || math.IsNaN(denom) || math.IsInf(denom, 0) {
			return subsurfaceExit{}
		}
		for c := range 3 {
			beta[c] = num[c] / denom
		}

		if step >= minSubsurfaceWalkStepsRR {
			maxCh := float32(max(beta[0], max(beta[1], beta[2])))
			if !(maxCh > 1e-6) || !isFinite32(maxCh) {
				return subsurfaceExit{}
			}
			if maxCh < subsurfaceRRThreshold {
				q := max(maxCh, subsurfaceRRMinSurvival)
				if rng.float32() >= q {
					return subsurfaceExit{}
				}
				invQ := 1 / float64(q)
				beta[0] *= invQ
				beta[1] *= invQ
				beta[2] *= invQ
			}
		}

		pos = nextPos
		dir = sampleHenyeyGreenstein(dir, g, rng.float32(), rng.float32())
	}

	return subsurfaceExit{}
}

func aabbContains(b math3d.AABB, p math3d.Vec3) bool {
	return p.X >= b.Min.X && p.X <= b.Max.X &&
		p.Y >= b.Min.Y && p.Y <= b.Max.Y &&
		p.Z >= b.Min.Z && p.Z <= b.Max.Z
}
